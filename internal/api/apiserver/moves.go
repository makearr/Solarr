package apiserver

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/api/authz"
	"github.com/makearr/Solarr/internal/db/settings"
)

// maxDrainBody bounds what a caller can make the server read for a drain request.
const maxDrainBody = 4 << 10

// ErrNothingToDrain means the root folder has no files on it -- not a
// server error, so writeError maps it to 409 rather than 500.
var ErrNothingToDrain = errors.New("root folder has no files to drain")

// DrainStarter starts or stops ADR-51's drain over a root; implemented in cmd/solarr so apiserver never imports the library store or mover.
type DrainStarter interface {
	StartDrain(ctx context.Context, rootFolderID int64, preview bool) (DrainPlanResult, error)
	StopDrain(ctx context.Context, rootFolderID int64) error
}

// ErrNothingToMove means the work has no file off the root it was asked to move to.
var ErrNothingToMove = errors.New("the work has no files to move to that root folder")

// ErrRootNotInWorkLibrary means a work was asked to move to a root folder none of its libraries use.
var ErrRootNotInWorkLibrary = errors.New("that root folder is not one of the work's libraries")

// WorkMover moves one work's files onto one root folder of its library (Sonarr's Edit -> root folder).
type WorkMover interface {
	StartWorkMove(ctx context.Context, workID, rootFolderID int64, preview bool) (DrainPlanResult, error)
}

// ErrMoveJobNotInState means a move job cannot be paused, resumed or cancelled from where it is.
var ErrMoveJobNotInState = errors.New("the move job is not in a state that allows that")

// MoveJobLister reads ADR-51 move jobs and stops, continues or cancels one.
type MoveJobLister interface {
	ListMoveJobs(ctx context.Context, filterReason, filterState string) ([]MoveJobRow, error)
	// Pause, Resume and Cancel answer settings.ErrNotFound for an unknown job and ErrMoveJobNotInState for a wrong state.
	PauseMoveJob(ctx context.Context, id int64) error
	ResumeMoveJob(ctx context.Context, id int64) error
	CancelMoveJob(ctx context.Context, id int64) error
}

// RenameStarter applies the naming template (section 11.8) to a root's files; it shares DrainPlanResult, whose shape is not drain-specific.
type RenameStarter interface {
	StartRename(ctx context.Context, rootFolderID int64, preview bool) (DrainPlanResult, error)
	// StartLibraryRename renames one library's works, or with workID one of them, on every root it uses, one plan per root.
	StartLibraryRename(ctx context.Context, categoryID, workID int64, preview bool) ([]RootRename, error)
}

// RootRename is one root's plan within a library rename.
type RootRename struct {
	RootFolderID int64
	Plan         DrainPlanResult
}

// DrainPlanResult is what one drain computation answered, in apiserver's own
// plain-data shape -- no mover.MovePlan or library types cross this
// boundary.
type DrainPlanResult struct {
	Accepted   bool
	MoveJobID  int64
	FilesTotal int64
	BytesTotal int64
	Moves      []DrainMoveRow
	Refused    []DrainRefusalRow
	RootDeltas []RootDeltaRow
}

// DrainMoveRow is one file a drain plan approved.
type DrainMoveRow struct {
	MediaObjectID int64
	// WorkID is the item the file belongs to, 0 when none does.
	WorkID           int64
	SourceRelPath    string
	DestRootFolderID int64
	DestRelPath      string
	SizeBytes        int64
	AffinityKey      string
	// Warnings are non-fatal notices about DestRelPath (naming's path-length advice); only rename plans fill it.
	Warnings []string
	// Companions are the files that move with it, current then new path.
	Companions []MoveCompanionRow
}

// MoveCompanionRow is one file that moves with a media file.
type MoveCompanionRow struct {
	SourceRelPath, DestRelPath string
}

// DrainRefusalRow is one file (or every file, for a whole-batch refusal) a
// drain plan could not place.
type DrainRefusalRow struct {
	MediaObjectID int64
	SourceRelPath string
	AffinityKey   string
	Reason        string
}

// RootDeltaRow is one root's own preview (Invariant 73).
type RootDeltaRow struct {
	RootFolderID       int64
	BytesIn            int64
	BytesOut           int64
	ResultingFreeBytes int64
}

// MoveJobRow is one move_job row.
type MoveJobRow struct {
	ID                    int64
	Reason, State         string
	SourceRootID          *int64
	FilesTotal, FilesDone int64
	BytesTotal, BytesDone int64
	CreatedAt             time.Time
	FinishedAt            *time.Time
	Error                 string
	// TypeChange is set on a move that took a work into a library of another media type.
	TypeChange *MoveJobTypeChange
	// MoveBackOf is the type-changing move this one takes back; 0 for any other.
	MoveBackOf int64
}

// MoveJobTypeChange is a work's move into a library of another media type, as the move job list shows it.
type MoveJobTypeChange struct {
	Title                        string
	FromCategoryID, ToCategoryID int64
	Settled, CanMoveBack         bool
	MovedBackBy                  int64
}

// DrainRootFolder computes ADR-51's plan for one root; administrator only because it can force accepts_new = 0 and move files.
func (s *Server) DrainRootFolder(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if s.drainStarter == nil {
		s.unavailable(w, "draining is not available")
		return
	}

	var body gen.DrainRootFolderJSONRequestBody
	if r.ContentLength != 0 {
		if !s.decodeBody(w, r, maxDrainBody, &body, "the request body could not be read") {
			return
		}
	}
	preview := body.Preview != nil && *body.Preview

	result, err := s.drainStarter.StartDrain(r.Context(), id, preview)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, s.drainPlanView(r.Context(), result))
}

// MoveWork moves one work's files to another root folder of its library, administrator only.
func (s *Server) MoveWork(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if s.workMover == nil {
		s.unavailable(w, "moving a work is not available")
		return
	}
	var body gen.MoveWorkJSONRequestBody
	if !s.decodeBody(w, r, maxDrainBody, &body, "name the root folder to move to") {
		return
	}
	if body.RootFolderId == 0 {
		s.badRequest(w, "name the root folder to move to")
		return
	}
	result, err := s.workMover.StartWorkMove(r.Context(), id, body.RootFolderId, body.Preview != nil && *body.Preview)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, s.drainPlanView(r.Context(), result))
}

// RenameRootFolder computes section 11.8's own rename plan for one root,
// administrator only -- it can move real files on disk, the same trust
// boundary DrainRootFolder's own doc comment states.
func (s *Server) RenameRootFolder(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if s.renameStarter == nil {
		s.unavailable(w, "renaming is not available")
		return
	}

	var body gen.RenameRootFolderJSONRequestBody
	if r.ContentLength != 0 {
		if !s.decodeBody(w, r, maxDrainBody, &body, "the request body could not be read") {
			return
		}
	}
	preview := body.Preview != nil && *body.Preview

	result, err := s.renameStarter.StartRename(r.Context(), id, preview)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, s.drainPlanView(r.Context(), result))
}

// StopDrainingRootFolder clears drain_state and restores accepts_new,
// administrator only.
func (s *Server) StopDrainingRootFolder(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if s.drainStarter == nil {
		s.unavailable(w, "draining is not available")
		return
	}
	if err := s.drainStarter.StopDrain(r.Context(), id); err != nil {
		writeError(w, s.logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// routeListMoveJobs parses the reason/state query parameters, mirroring
// routeListImportSessions.
func (s *Server) routeListMoveJobs(w http.ResponseWriter, r *http.Request) {
	var params gen.ListMoveJobsParams
	query := r.URL.Query()
	if raw := query.Get("reason"); raw != "" {
		reason := gen.ListMoveJobsParamsReason(raw)
		params.Reason = &reason
	}
	if raw := query.Get("state"); raw != "" {
		state := gen.ListMoveJobsParamsState(raw)
		params.State = &state
	}
	s.ListMoveJobs(w, r, params)
}

// ListMoveJobs lists move jobs newest first, filtered by reason and state; any authenticated caller, since jobs carry no per-category visibility.
func (s *Server) ListMoveJobs(w http.ResponseWriter, r *http.Request, params gen.ListMoveJobsParams) {
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	if s.moveJobs == nil {
		s.unavailable(w, "move jobs are not available")
		return
	}

	filterReason, filterState := "", ""
	if params.Reason != nil {
		filterReason = string(*params.Reason)
	}
	if params.State != nil {
		filterState = string(*params.State)
	}
	rows, err := s.moveJobs.ListMoveJobs(r.Context(), filterReason, filterState)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	views := make([]gen.MoveJob, len(rows))
	for i, row := range rows {
		views[i] = moveJobView(row)
		if access.Role() != settings.RoleAdmin {
			// A title or a path can be of a library this account does not see.
			views[i].TypeChange, views[i].Error = nil, nil
		}
	}
	writeJSON(w, s.logger, http.StatusOK, views)
}

// workOfFile is the item a file belongs to, 0 when it has none or cannot be read: its path is then shown without a link.
func (s *Server) workOfFile(ctx context.Context, mediaObjectID int64) int64 {
	if s.fileWorks == nil {
		return 0
	}
	works, err := s.fileWorks(ctx, mediaObjectID)
	if err != nil || len(works) == 0 {
		return 0
	}
	return works[0]
}

// drainPlanView names each moved file's item, so the plan can link to it.
func (s *Server) drainPlanView(ctx context.Context, result DrainPlanResult) gen.DrainPlan {
	for i, move := range result.Moves {
		result.Moves[i].WorkID = s.workOfFile(ctx, move.MediaObjectID)
	}
	view := gen.DrainPlan{
		Accepted: result.Accepted, FilesTotal: result.FilesTotal, BytesTotal: result.BytesTotal,
		Moves: make([]gen.DrainMove, len(result.Moves)), Refused: make([]gen.DrainRefusal, len(result.Refused)),
		RootDeltas: make([]gen.RootDelta, len(result.RootDeltas)),
	}
	if result.MoveJobID != 0 {
		view.MoveJobId = &result.MoveJobID
	}
	for i, m := range result.Moves {
		view.Moves[i] = gen.DrainMove{
			MediaObjectId: m.MediaObjectID, DestRootFolderId: m.DestRootFolderID,
			DestRelPath: m.DestRelPath, SizeBytes: m.SizeBytes, AffinityKey: m.AffinityKey,
		}
		if m.WorkID != 0 {
			view.Moves[i].WorkId = &m.WorkID
		}
		if m.SourceRelPath != "" {
			view.Moves[i].SourceRelPath = &m.SourceRelPath
		}
		// warnings is omitempty: omitted when empty, unlike required fields such as proxy_bypass that must never serialise as null.
		if len(m.Warnings) > 0 {
			view.Moves[i].Warnings = &m.Warnings
		}
		if len(m.Companions) > 0 {
			companions := make([]gen.MoveCompanion, len(m.Companions))
			for k, companion := range m.Companions {
				companions[k] = gen.MoveCompanion{SourceRelPath: companion.SourceRelPath, DestRelPath: companion.DestRelPath}
			}
			view.Moves[i].Companions = &companions
		}
	}
	for i, refusal := range result.Refused {
		view.Refused[i] = gen.DrainRefusal{
			MediaObjectId: refusal.MediaObjectID, SourceRelPath: strPtr(refusal.SourceRelPath), AffinityKey: refusal.AffinityKey, Reason: refusal.Reason,
		}
	}
	for i, delta := range result.RootDeltas {
		view.RootDeltas[i] = gen.RootDelta{
			RootFolderId: delta.RootFolderID, BytesIn: delta.BytesIn, BytesOut: delta.BytesOut,
			ResultingFreeBytes: delta.ResultingFreeBytes,
		}
	}
	return view
}

func moveJobView(row MoveJobRow) gen.MoveJob {
	view := gen.MoveJob{
		Id: row.ID, Reason: gen.MoveJobReason(row.Reason), State: gen.MoveJobState(row.State),
		FilesTotal: row.FilesTotal, FilesDone: row.FilesDone,
		BytesTotal: row.BytesTotal, BytesDone: row.BytesDone, CreatedAt: row.CreatedAt,
	}
	if row.SourceRootID != nil {
		view.SourceRootId = row.SourceRootID
	}
	if row.FinishedAt != nil {
		view.FinishedAt = row.FinishedAt
	}
	if row.Error != "" {
		view.Error = &row.Error
	}
	if change := row.TypeChange; change != nil {
		view.TypeChange = &gen.MoveJobTypeChange{
			Title: change.Title, FromCategoryId: change.FromCategoryID, ToCategoryId: change.ToCategoryID,
			Settled: change.Settled, CanMoveBack: change.CanMoveBack,
		}
		if change.MovedBackBy != 0 {
			view.TypeChange.MovedBackBy = &change.MovedBackBy
		}
	}
	if row.MoveBackOf != 0 {
		view.MoveBackOf = &row.MoveBackOf
	}
	return view
}

// moveJobAction runs one of the controls an administrator has over a move job.
func (s *Server) moveJobAction(w http.ResponseWriter, r *http.Request, act func(MoveJobLister, context.Context, int64) error) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if s.moveJobs == nil {
		s.unavailable(w, "move jobs are not available")
		return
	}
	id, err := parsePathID(w, s, r, "id", "a move job id must be a number")
	if err != nil {
		return
	}
	if err := act(s.moveJobs, r.Context(), id); err != nil {
		writeError(w, s.logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// PauseMoveJob stops a move job after the file in hand.
func (s *Server) PauseMoveJob(w http.ResponseWriter, r *http.Request, _ int64) {
	s.moveJobAction(w, r, MoveJobLister.PauseMoveJob)
}

// ResumeMoveJob continues a paused move job.
func (s *Server) ResumeMoveJob(w http.ResponseWriter, r *http.Request, _ int64) {
	s.moveJobAction(w, r, MoveJobLister.ResumeMoveJob)
}

// CancelMoveJob ends a move job that has not finished.
func (s *Server) CancelMoveJob(w http.ResponseWriter, r *http.Request, _ int64) {
	s.moveJobAction(w, r, MoveJobLister.CancelMoveJob)
}
