package apiserver

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/api/authz"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/paginate"
)

// UnidentifiedReader lists F29's manual identification queue. Defined here and
// implemented by the caller, so this package never imports the library store
// (WorksReader's own doc comment explains the same choice).
type UnidentifiedReader interface {
	ListUnidentified(ctx context.Context, rootFolderIDs []int64, cursor paginate.Cursor, pageSize int) ([]UnidentifiedRow, error)
}

// UnidentifiedCandidate is one ranked suggestion the chain found but was not
// confident enough to resolve automatically.
type UnidentifiedCandidate struct {
	Strategy   string
	Provider   string
	ExternalID string
	Confidence float64
	Title      string
	Date       string
	Studio     string
	Picture    string
}

// UnidentifiedRow is one queued file.
type UnidentifiedRow struct {
	MediaObjectID int64
	RootFolderID  int64
	RelPath       string
	Candidates    []UnidentifiedCandidate
	FirstSeenAt   time.Time
	LastSeenAt    time.Time
	// NextTryAt is zero when the file is due now.
	NextTryAt time.Time
}

// ListUnidentified returns a page of F29's manual identification queue, oldest
// first, filtered to what the caller may see the same way ListWorks is
// (Invariant 37: a hidden category's files are excluded, never 403).
func (s *Server) ListUnidentified(w http.ResponseWriter, r *http.Request, params gen.ListUnidentifiedParams) {
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	cursor, err := paginate.Decode(derefOr(params.Cursor, ""))
	if err != nil {
		writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "Bad request", err.Error())
		return
	}
	limit := paginate.ClampLimit(derefOr(params.Limit, 0))

	if s.unidentified == nil {
		writeProblem(w, s.logger, http.StatusServiceUnavailable, TypeUnavailable,
			"Unavailable", "the library is not available")
		return
	}

	// Root-folder-only: an unidentified file is physical with no desired_item.category_id, so the category half of ADR-27 has nothing to gate.
	rootFolderIDs, _, err := s.visibility(access, params.CategoryId)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}

	rows, err := s.unidentified.ListUnidentified(r.Context(), rootFolderIDs, cursor, limit+1)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, buildUnidentifiedPage(rows, limit))
}

// UnidentifiedResolver confirms a candidate for one queued file (section
// 21.3's manual-resolve action). Defined here and implemented by the caller,
// same reasoning as UnidentifiedReader's own doc comment.
type UnidentifiedResolver interface {
	// GetUnidentified answers one queued entry, for the visibility check
	// before resolving it. A missing id wraps sql.ErrNoRows.
	GetUnidentified(ctx context.Context, mediaObjectID int64) (UnidentifiedRow, error)
	// ResolveUnidentified places the file through its library's media type (categoryID, or the root folder's first)
	// and clears the queue entry; wholeFolder does the same for every file queued beside it.
	ResolveUnidentified(
		ctx context.Context, mediaObjectID int64, categoryID *int64, placement FilePlacement, wholeFolder bool,
	) (workID, resolved int64, err error)
	// MoveUnidentified previews, and unless preview starts, moving a queued file into a library its root folder does not
	// serve; rootFolderID 0 takes that library's first root.
	MoveUnidentified(
		ctx context.Context, mediaObjectID, categoryID, rootFolderID int64, preview bool,
	) (UnidentifiedMove, error)
	// MarkNotMedia takes a queued file out of the queue for good.
	MarkNotMedia(ctx context.Context, mediaObjectID int64) error
	// IdentificationAttempts answers a file's recorded identification runs, newest first.
	IdentificationAttempts(ctx context.Context, mediaObjectID int64) ([]IdentificationAttempt, error)
	// TakeBackMatch detaches a folder's files from their works and holds them in the queue; answers the files and the works removed.
	TakeBackMatch(ctx context.Context, rootFolderID int64, directory string, recursive bool) (files int, worksRemoved []string, err error)
}

// UnidentifiedMove is where a queued file would go, or is going.
type UnidentifiedMove struct {
	// Roots are the library's root folders that can take it, RootFolderID the one this answer is about.
	Roots        []UnidentifiedMoveRoot
	RootFolderID int64
	From, To     string
	SizeBytes    int64
	// Instant is a rename on one filesystem; otherwise the file is copied, verified and the original removed.
	Instant    bool
	Companions int
	// Refusal says why it cannot move, empty when it can.
	Refusal string
	Started bool
}

// UnidentifiedMoveRoot is one destination root folder.
type UnidentifiedMoveRoot struct {
	ID   int64
	Path string
}

// MoveUnidentified previews or starts the move of a queued file into another library. Administrator only.
func (s *Server) MoveUnidentified(w http.ResponseWriter, r *http.Request, mediaObjectID int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if _, _, ok := s.queuedFile(w, r, mediaObjectID); !ok {
		return
	}
	var body gen.MoveUnidentifiedJSONRequestBody
	if !s.decodeBody(w, r, maxImportBody, &body, "category_id is required") {
		return
	}
	var rootFolderID int64
	if body.RootFolderId != nil {
		rootFolderID = *body.RootFolderId
	}
	move, err := s.unidentifiedResolver.MoveUnidentified(
		r.Context(), mediaObjectID, body.CategoryId, rootFolderID, body.Preview != nil && *body.Preview)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	roots := make([]gen.UnidentifiedMoveRoot, len(move.Roots))
	for index, root := range move.Roots {
		roots[index] = gen.UnidentifiedMoveRoot{Id: root.ID, Path: root.Path}
	}
	writeJSON(w, s.logger, http.StatusOK, gen.UnidentifiedMove{
		Roots: roots, RootFolderId: move.RootFolderID, From: move.From, To: move.To, SizeBytes: move.SizeBytes,
		Instant: move.Instant, Companions: move.Companions, Refusal: move.Refusal, Started: move.Started,
	})
}

// IdentificationAttempt is one identification run for a file.
type IdentificationAttempt struct {
	At      time.Time
	Outcome string
	Passes  []IdentificationPass
}

// IdentificationPass is one pass of a run and the candidates it weighed.
type IdentificationPass struct {
	Pass, Outcome string
	Candidates    []IdentificationCandidate
}

// IdentificationCandidate is one candidate a pass weighed.
type IdentificationCandidate struct {
	Strategy, Provider, ExternalID string
	Confidence                     float64
	Evidence                       []IdentificationEvidence
}

// IdentificationEvidence is one fact a verdict rests on.
type IdentificationEvidence struct {
	Kind, Detail string
}

// FilePlacement is what a person said a waiting file is: a work, and for a type with groups its group and parts.
type FilePlacement struct {
	Provider, ExternalID string
	Group                int
	Parts                []int
}

// ErrUnsupportedProvider mirrors music.ErrUnsupportedProvider without this
// package importing internal/media/music (WorksReader's own doc comment explains
// why) -- the caller's adapter translates.
var ErrUnsupportedProvider = errors.New("apiserver: unsupported provider for manual resolve")

// ResolveUnidentified confirms a candidate for one queued file (section 21.3).
// A file under a root folder the caller cannot read answers 404, the same as
// missing (Invariant 37).
func (s *Server) ResolveUnidentified(w http.ResponseWriter, r *http.Request, mediaObjectID int64) {
	access, entry, ok := s.queuedFile(w, r, mediaObjectID)
	if !ok {
		return
	}
	var body gen.ResolveUnidentifiedJSONRequestBody
	if !s.decodeBody(w, r, maxImportBody, &body, "the request body could not be read") {
		return
	}
	// Placing a file adds a work, as Add does: manage on the library it lands in.
	if body.CategoryId == nil {
		body.CategoryId = s.firstManagedLibrary(access, entry.RootFolderID)
	}
	if body.CategoryId == nil && !s.managesAnyLibraryOf(w, access, entry.RootFolderID) {
		return
	}
	if body.CategoryId != nil {
		if err := access.Require(*body.CategoryId, settings.PermissionManage); err != nil {
			writeError(w, s.logger, err)
			return
		}
	}

	placement := FilePlacement{Provider: body.Provider, ExternalID: body.ExternalId}
	if body.Group != nil {
		placement.Group = *body.Group
	}
	if body.Parts != nil {
		placement.Parts = *body.Parts
	}
	wholeFolder := body.WholeFolder != nil && *body.WholeFolder
	workID, resolved, err := s.unidentifiedResolver.ResolveUnidentified(r.Context(), mediaObjectID, body.CategoryId, placement, wholeFolder)
	if err != nil {
		if errors.Is(err, ErrUnsupportedProvider) {
			writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "Bad request", err.Error())
			return
		}
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, map[string]int64{"work_id": workID, "resolved": resolved})
}

// MarkUnidentifiedNotMedia takes a queued file out of the queue for good (F29's "not media").
func (s *Server) MarkUnidentifiedNotMedia(w http.ResponseWriter, r *http.Request, mediaObjectID int64) {
	access, entry, ok := s.queuedFile(w, r, mediaObjectID)
	if !ok || !s.managesAnyLibraryOf(w, access, entry.RootFolderID) {
		return
	}
	if err := s.unidentifiedResolver.MarkNotMedia(r.Context(), mediaObjectID); err != nil {
		writeError(w, s.logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// queuedFile answers 404 for a file that is not queued or sits under a root folder the
// caller cannot read (Invariant 37); a queued file is by definition physical, so root folders decide.
func (s *Server) queuedFile(
	w http.ResponseWriter, r *http.Request, mediaObjectID int64,
) (authz.Access, UnidentifiedRow, bool) {
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return access, UnidentifiedRow{}, false
	}
	if s.unidentifiedResolver == nil {
		writeProblem(w, s.logger, http.StatusServiceUnavailable, TypeUnavailable,
			"Unavailable", "manual resolution is not available")
		return access, UnidentifiedRow{}, false
	}
	entry, err := s.unidentifiedResolver.GetUnidentified(r.Context(), mediaObjectID)
	if errors.Is(err, sql.ErrNoRows) {
		writeProblem(w, s.logger, http.StatusNotFound, TypeNotFound, "Not found", "no such queued file")
		return access, UnidentifiedRow{}, false
	}
	if err != nil {
		writeError(w, s.logger, err)
		return access, UnidentifiedRow{}, false
	}
	rootFolderIDs, _, err := s.visibility(access, nil)
	if err != nil {
		writeError(w, s.logger, err)
		return access, UnidentifiedRow{}, false
	}
	if !sharesAnID(rootFolderIDs, []int64{entry.RootFolderID}) {
		writeProblem(w, s.logger, http.StatusNotFound, TypeNotFound, "Not found", "no such queued file")
		return access, UnidentifiedRow{}, false
	}
	return access, entry, true
}

// firstManagedLibrary is the first library of rootFolderID the caller manages, nil for none.
func (s *Server) firstManagedLibrary(access authz.Access, rootFolderID int64) *int64 {
	for _, categoryID := range s.auth.Settings.Snapshot().CategoriesForRootFolder(rootFolderID) {
		if access.Permission(categoryID).AtLeast(settings.PermissionManage) {
			return &categoryID
		}
	}
	return nil
}

// managesAnyLibraryOf answers 403 unless the caller manages one of rootFolderID's libraries, or is an administrator.
func (s *Server) managesAnyLibraryOf(w http.ResponseWriter, access authz.Access, rootFolderID int64) bool {
	if access.IsSystem() || access.Role() == settings.RoleAdmin || s.firstManagedLibrary(access, rootFolderID) != nil {
		return true
	}
	writeProblem(w, s.logger, http.StatusForbidden, TypeForbidden, "Forbidden", "managing this library is not permitted")
	return false
}

func buildUnidentifiedPage(rows []UnidentifiedRow, limit int) gen.UnidentifiedPage {
	items := rows
	var nextCursor string
	if len(rows) > limit {
		items = rows[:limit]
		last := items[len(items)-1]
		nextCursor = paginate.Cursor{Sort: last.FirstSeenAt.Unix(), ID: last.MediaObjectID}.Encode()
	}

	views := make([]gen.UnidentifiedFile, len(items))
	for index, row := range items {
		views[index] = gen.UnidentifiedFile{
			MediaObjectId: row.MediaObjectID, RootFolderId: row.RootFolderID, RelPath: row.RelPath,
			Candidates:  toCandidateViews(row.Candidates),
			FirstSeenAt: row.FirstSeenAt, LastSeenAt: row.LastSeenAt, NextTryAt: optionalTime(row.NextTryAt),
		}
	}

	page := gen.UnidentifiedPage{Items: views}
	if nextCursor != "" {
		page.NextCursor = &nextCursor
	}
	return page
}

func toCandidateViews(from []UnidentifiedCandidate) []gen.UnidentifiedCandidate {
	views := make([]gen.UnidentifiedCandidate, len(from))
	for index, candidate := range from {
		view := gen.UnidentifiedCandidate{Strategy: candidate.Strategy, Confidence: float32(candidate.Confidence)}
		if candidate.Provider != "" {
			view.Provider = &candidate.Provider
		}
		if candidate.ExternalID != "" {
			view.ExternalId = &candidate.ExternalID
		}
		if candidate.Title != "" {
			view.Title = &candidate.Title
		}
		if candidate.Date != "" {
			view.Date = &candidate.Date
		}
		if candidate.Studio != "" {
			view.Studio = &candidate.Studio
		}
		if candidate.Picture != "" {
			view.PictureUrl = &candidate.Picture
		}
		views[index] = view
	}
	return views
}

// ListIdentificationAttempts answers how identification of a queued file went. A file under a
// root folder the caller cannot read answers 404, the same as missing (Invariant 37).
func (s *Server) ListIdentificationAttempts(w http.ResponseWriter, r *http.Request, mediaObjectID int64) {
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	if s.unidentifiedResolver == nil {
		writeProblem(w, s.logger, http.StatusServiceUnavailable, TypeUnavailable,
			"Unavailable", "identification history is not available")
		return
	}
	entry, err := s.unidentifiedResolver.GetUnidentified(r.Context(), mediaObjectID)
	if errors.Is(err, sql.ErrNoRows) {
		writeProblem(w, s.logger, http.StatusNotFound, TypeNotFound, "Not found", "no such queued file")
		return
	}
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	rootFolderIDs, _, err := s.visibility(access, nil)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	if !sharesAnID(rootFolderIDs, []int64{entry.RootFolderID}) {
		writeProblem(w, s.logger, http.StatusNotFound, TypeNotFound, "Not found", "no such queued file")
		return
	}

	attempts, err := s.unidentifiedResolver.IdentificationAttempts(r.Context(), mediaObjectID)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	views := make([]gen.IdentificationAttempt, len(attempts))
	for i, attempt := range attempts {
		passes := make([]gen.IdentificationPass, len(attempt.Passes))
		for j, pass := range attempt.Passes {
			candidates := make([]gen.IdentificationCandidate, len(pass.Candidates))
			for k, candidate := range pass.Candidates {
				view := gen.IdentificationCandidate{
					Strategy: candidate.Strategy, Confidence: float32(candidate.Confidence),
					Evidence: toEvidenceViews(candidate.Evidence),
				}
				if candidate.Provider != "" {
					view.Provider = &candidate.Provider
				}
				if candidate.ExternalID != "" {
					view.ExternalId = &candidate.ExternalID
				}
				candidates[k] = view
			}
			passes[j] = gen.IdentificationPass{Pass: pass.Pass, Outcome: pass.Outcome, Candidates: candidates}
		}
		views[i] = gen.IdentificationAttempt{
			AttemptedAt: attempt.At, Outcome: gen.IdentificationAttemptOutcome(attempt.Outcome), Passes: passes,
		}
	}
	file := gen.UnidentifiedFile{
		MediaObjectId: entry.MediaObjectID, RootFolderId: entry.RootFolderID, RelPath: entry.RelPath,
		Candidates: toCandidateViews(entry.Candidates), FirstSeenAt: entry.FirstSeenAt, LastSeenAt: entry.LastSeenAt,
		NextTryAt: optionalTime(entry.NextTryAt),
	}
	writeJSON(w, s.logger, http.StatusOK, gen.IdentificationAttemptList{File: file, Items: views})
}

func toEvidenceViews(from []IdentificationEvidence) []gen.IdentificationEvidence {
	views := make([]gen.IdentificationEvidence, len(from))
	for i, evidence := range from {
		views[i] = gen.IdentificationEvidence{Kind: evidence.Kind, Detail: evidence.Detail}
	}
	return views
}

// optionalTime is nil for the zero time, so a due file carries no next_try_at.
func optionalTime(at time.Time) *time.Time {
	if at.IsZero() {
		return nil
	}
	return &at
}

// UnmatchFolder takes back the match of a folder's files: they wait unidentified, held out of the scans' identification.
func (s *Server) UnmatchFolder(w http.ResponseWriter, r *http.Request) {
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	if s.unidentifiedResolver == nil {
		writeProblem(w, s.logger, http.StatusServiceUnavailable, TypeUnavailable, "Unavailable", "manual resolution is not available")
		return
	}
	var body gen.UnmatchFolderJSONRequestBody
	if !s.decodeBody(w, r, maxImportBody, &body, "the request body could not be read") {
		return
	}
	directory := strings.Trim(path.Clean("/"+body.Directory), "/")
	if strings.Contains(body.Directory, "..") {
		writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "Bad request", "the folder must lie below the root folder")
		return
	}
	rootFolderIDs, _, err := s.visibility(access, nil)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	if !slices.Contains(rootFolderIDs, body.RootFolderId) {
		writeProblem(w, s.logger, http.StatusNotFound, TypeNotFound, "Not found", "no such root folder")
		return
	}
	if !s.managesAnyLibraryOf(w, access, body.RootFolderId) {
		return
	}
	files, removed, err := s.unidentifiedResolver.TakeBackMatch(r.Context(), body.RootFolderId, directory, body.Recursive != nil && *body.Recursive)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	if removed == nil {
		removed = []string{}
	}
	writeJSON(w, s.logger, http.StatusOK, map[string]any{"files": files, "works_removed": removed})
}
