package apiserver

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/platform/paginate"
)

// ImportSessionLister reads ADR-48 sessions and units; implemented in cmd/solarr so apiserver never imports internal/db/library.
type ImportSessionLister interface {
	ListImportSessions(ctx context.Context, query ImportSessionQuery) ([]ImportSessionRow, error)
	GetImportSession(ctx context.Context, id int64) (ImportSessionRow, error)
	ListImportUnits(ctx context.Context, sessionID int64, filterDecision string, afterID int64, limit int) ([]ImportUnitRow, error)
	// CancelImportSession only flips the flag the job itself polls for (ADR-48).
	CancelImportSession(ctx context.Context, id int64) error
	// DismissImportSession hides a finished session from the screen without
	// deleting anything it recorded.
	DismissImportSession(ctx context.Context, id int64) error
	// DismissFinishedImportSessions hides every stopped session holding nothing for review and answers how many.
	DismissFinishedImportSessions(ctx context.Context) (int64, error)
	// RevertImportSession undoes every file a session placed (ADR-48).
	RevertImportSession(ctx context.Context, id int64, retainHours int) (ImportRevertResult, error)
	// AssignImportCategory gives a session a destination category and places
	// everything it already decided COMMIT but never placed (todo 4.9's
	// "assign a category later" UI action -- a session can start with none).
	AssignImportCategory(ctx context.Context, id, categoryID int64) (ImportPlacementJob, error)
	// CommitImportUnit force-commits one QUEUE-decision unit by hand
	// ("commit what was held"), using the same top-ranked candidate IDENTIFY
	// already found.
	CommitImportUnit(ctx context.Context, sessionID, unitID int64, as *ImportIdentity, choice ImportChoice) (ImportUnitRow, error)
	// DismissImportUnit gives up the files a pairing left out.
	DismissImportUnit(ctx context.Context, sessionID, unitID int64) (ImportUnitRow, error)
	// PairImportUnit shows a held unit's files beside an album's tracks; a nil as takes its top candidate.
	PairImportUnit(ctx context.Context, sessionID, unitID int64, as *ImportIdentity, fingerprint bool) (gen.ImportPairing, error)
	// MoveImportUnit sends a held unit to another library, which reads it and holds it for a confirmation.
	MoveImportUnit(ctx context.Context, sessionID, unitID, categoryID int64) (ImportUnitRow, error)
	// CommitHeldImportUnits force-commits the units a session held for
	// review, all of them or the named subset -- CommitImportUnit repeated,
	// best-effort.
	CommitHeldImportUnits(ctx context.Context, sessionID int64, unitIDs []int64, choice ImportChoice) (ImportPlacementJob, error)
}

// ImportUnitOtherType is CommitImportUnit's refusal of a unit whose best reading is another media type's.
type ImportUnitOtherType struct{ MediaType, Title string }

func (e ImportUnitOtherType) Error() string {
	return fmt.Sprintf("apiserver: the unit reads best as %s %q", e.MediaType, e.Title)
}

// ErrImportSessionNotRunning is CancelImportSession's refusal to a non-running session.
var ErrImportSessionNotRunning = errors.New("apiserver: import session is not running")

// ErrImportSessionNotFinished is DismissImportSession's refusal to hide a
// session that is still running.
var ErrImportSessionNotFinished = errors.New("apiserver: import session has not finished")

// ErrImportSessionNotRevertible is RevertImportSession's refusal to a
// session not yet finished, or already reverted.
var ErrImportSessionNotRevertible = errors.New("apiserver: import session cannot be reverted from its current state")

// ErrImportSessionPlacing is RevertImportSession's refusal while a placement of the session is still pending or running.
var ErrImportSessionPlacing = errors.New("apiserver: a placement of this import session is still running")

// ErrImportSessionCategoryAlreadySet is AssignImportCategory's refusal to
// re-point an already-targeted session at a different category.
var ErrImportSessionCategoryAlreadySet = errors.New("apiserver: import session already has a category")

// ImportChoice is what a person chose for units imported by hand; the zero value places each as its own guess.
type ImportChoice struct {
	CategoryID           int64
	Monitor, Source      string
	Monitors             map[int64]string
	Provider, ExternalID string
	ExcludedIDs          []int64
}

// ImportIdentity is the album a person named for a unit, instead of the one identification ranked first.
type ImportIdentity struct {
	Provider, ExternalID string
	// ReleaseID and Pairs are a person's own file-by-file placing, both empty otherwise.
	ReleaseID string
	Pairs     []gen.ImportPair
}

// ErrImportSessionReverted is AssignImportCategory's and CommitImportUnit's
// refusal to place anything new into a session whose own placements were
// already undone.
var ErrImportSessionReverted = errors.New("apiserver: import session was reverted")

// ErrImportSessionHasNoCategory is CommitImportUnit's refusal when the
// session has no destination yet -- assign one first.
var ErrImportSessionHasNoCategory = errors.New("apiserver: import session has no category")

// ErrImportUnitNotQueued is CommitImportUnit's refusal to override a unit
// that is not currently QUEUE.
var ErrImportUnitNotQueued = errors.New("apiserver: import unit is not queued for review")

// ErrImportUnitHasNoCandidate is CommitImportUnit's refusal when IDENTIFY
// never ranked anything for this unit.
var ErrImportUnitHasNoCandidate = errors.New("apiserver: import unit has no candidate to commit")

// ImportDestinationTaken is CommitImportUnit's refusal when a file is already where the unit's would go.
type ImportDestinationTaken struct{ Path string }

func (e ImportDestinationTaken) Error() string {
	return "apiserver: a file is already at " + e.Path
}

// ErrImportUnitChanged is CommitImportUnit's refusal when a re-walk of the
// unit's own directory no longer matches what WALK originally found.
var ErrImportUnitChanged = errors.New("apiserver: import unit's own files no longer match what was inspected")

// ErrNoPlacement is the unit's category has no writable root; mapped at this boundary so it is not a generic failure.
var ErrNoPlacement = errors.New("apiserver: no writable root folder to place this unit under")

// ErrBlockedContent is the unit's hash matches blocked_content (ADR-53); translated like ErrNoPlacement.
var ErrBlockedContent = errors.New("apiserver: this content is blocked and cannot be committed")

// ImportRevertResult is what one session's revert actually did.
type ImportRevertResult struct {
	UnitsReverted, WorksDeleted, EditionsDeleted int64
	RecycledPaths                                []string
	// RestoredPaths are files an upgrade had displaced that the revert brought back; NotRestoredPaths could not be.
	RestoredPaths, NotRestoredPaths []string
}

// ImportPlacementJob is the import-pool job a manual placement was handed to; AlreadyQueued is a placement of the same
// session that was waiting or running, whose job this is.
type ImportPlacementJob struct {
	JobID         int64
	AlreadyQueued bool
}

// ImportInspector enqueues ADR-48's own inspection job. Its own interface,
// separate from ImportSessionLister, since a real caller might reasonably
// want reads without the write (or the reverse).
type ImportInspector interface {
	// InspectImport reports alreadyQueued when an identical import of the path is waiting or running, which absorbs this one.
	InspectImport(ctx context.Context, sourcePath, origin string, categoryID *int64, preview, bestMatch bool) (alreadyQueued bool, err error)
}

// ImportSessionQuery is one page of sessions: newest first, after the cursor's (started_at, id) when HasCursor.
type ImportSessionQuery struct {
	State                       string
	IncludeDismissed, Attention bool
	Limit                       int
	HasCursor                   bool
	BeforeStartedAt             time.Time
	BeforeID                    int64
}

// ImportSessionRow is one import_session row.
type ImportSessionRow struct {
	ID                                      int64
	SourcePath, Origin                      string
	CategoryID                              *int64
	State                                   string
	Threshold                               float64
	UnitsTotal, UnitsCommitted, UnitsQueued int64
	UnitsWaiting                            int64
	UnitsIdentifying                        int64
	UnitsSkipped, UnitsFailed               int64
	UnitsEstimated                          *int64
	// LibraryIDs are where the units of a session without a library of its own went; UnitsUnassigned still need one.
	LibraryIDs      []int64
	UnitsUnassigned int64
	BytesImported   int64
	StartedAt       time.Time
	FinishedAt      *time.Time
	Error           string
	DismissedAt     *time.Time
}

// ImportEvidenceSignal is one GROUP signal that shaped a unit's boundary.
type ImportEvidenceSignal struct{ Kind, Detail string }

// ImportEvidence is every signal recorded for one unit (ADR-10 shape).
type ImportEvidence struct {
	Signals   []ImportEvidenceSignal
	Ambiguous bool
}

// ImportCandidate is one IDENTIFY strategy's ranked answer for a unit.
type ImportCandidate struct {
	Strategy             string
	WorkID               *int64
	Provider, ExternalID string
	Confidence           float64
	Evidence             []IdentificationEvidence
	Why                  []MatchComparison
	Against              string
}

// MatchComparison is one thing compared for a candidate and how far it agreed.
type MatchComparison struct {
	Kind      string
	Agreement float64
}

// ImportUnitRow is one import_unit row.
type ImportUnitRow struct {
	ID, SessionID  int64
	RelPath, Shape string
	// FileName is the file of a one-file unit in a shared folder; empty otherwise.
	FileName          string
	FileCount, Bytes  int64
	Confidence        float64
	Decision          string
	WorkID, EditionID *int64
	// CategoryID is the library a Best match import routed the unit to; nil for one placed into its session's.
	CategoryID *int64
	// Quality and Languages are what the unit's name says of its files; both empty when it says nothing.
	Quality    string
	Languages  []string
	Evidence   ImportEvidence
	Candidates []ImportCandidate
	Reason     string
	// TransferMethods is how this unit's files were actually placed, empty
	// until it is committed and for units committed before it was recorded.
	TransferMethods []TransferMethodCount
}

// TransferMethodCount is how many of a unit's files arrived by one rung of
// the import transfer ladder.
type TransferMethodCount struct {
	Method string
	Files  int64
}

// ErrImportSourceRefused is a source folder an import must not walk (a library root, the folder holding one, Solarr's own
// workspace); answered as 409 naming it.
var ErrImportSourceRefused = errors.New("apiserver: import source refused")

// ErrImportRevertBlocked is a revert that could not move a file; the text names the file and the reason, and a retry may work.
var ErrImportRevertBlocked = errors.New("the revert stopped")

// importOrigins are the origins the API accepts, the spec's enum.
var importOrigins = []string{"manual", "acquisition", "watched", "adoption"}

// InspectImport enqueues ADR-48's own inspection job. Administrator only --
// it points a real filesystem walk at whatever path the caller names, the
// same trust boundary a root folder's own path already carries.
func (s *Server) InspectImport(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if s.importInspector == nil {
		s.unavailable(w, "import inspection is not available")
		return
	}

	var body gen.InspectImportJSONRequestBody
	if !s.decodeBody(w, r, maxImportBody, &body, "the request body could not be read") {
		return
	}
	if body.SourcePath == "" {
		s.badRequest(w, "source_path is required")
		return
	}
	origin := "manual"
	if body.Origin != nil {
		origin = string(*body.Origin)
	}
	if !slices.Contains(importOrigins, origin) {
		s.badRequest(w, "origin must be one of "+strings.Join(importOrigins, ", "))
		return
	}
	// Cleaned here, so the job and its action key see one spelling of the folder.
	source := path.Clean(body.SourcePath)
	if !path.IsAbs(source) || source == "/" || slices.Contains(strings.Split(body.SourcePath, "/"), "..") {
		s.badRequest(w, "source_path must be an absolute folder path, not the root of the file system and without '..'")
		return
	}
	body.SourcePath = source

	preview := body.Preview != nil && *body.Preview
	alreadyQueued, err := s.importInspector.InspectImport(r.Context(), body.SourcePath, origin, body.CategoryId, preview,
		derefOr(body.BestMatch, false))
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, s.logger, http.StatusAccepted, gen.ImportInspectResult{Enqueued: true, AlreadyQueued: alreadyQueued})
}

// routeListImportSessions parses the state query parameter.
func (s *Server) routeListImportSessions(w http.ResponseWriter, r *http.Request) {
	var params gen.ListImportSessionsParams
	if raw := r.URL.Query().Get("state"); raw != "" {
		state := gen.ListImportSessionsParamsState(raw)
		params.State = &state
	}
	if r.URL.Query().Get("include_dismissed") == "true" {
		include := true
		params.IncludeDismissed = &include
	}
	query := r.URL.Query()
	if query.Get("attention") == "true" {
		attention := true
		params.Attention = &attention
	}
	if raw := query.Get("limit"); raw != "" {
		limit, err := strconv.Atoi(raw)
		if err != nil || limit < 1 {
			s.badRequest(w, "limit must be a positive number")
			return
		}
		params.Limit = &limit
	}
	if raw := query.Get("before_id"); raw != "" {
		beforeID, err := strconv.ParseInt(raw, 10, 64)
		beforeStarted, errStarted := strconv.ParseInt(query.Get("before_started_at"), 10, 64)
		if err != nil || errStarted != nil {
			s.badRequest(w, "before_id needs before_started_at")
			return
		}
		params.BeforeId, params.BeforeStartedAt = &beforeID, &beforeStarted
	}
	s.ListImportSessions(w, r, params)
}

// routeListImportUnits parses the id path parameter and the decision/
// after_id/limit query parameters, mirroring routeListBlockedContent.
func (s *Server) routeListImportUnits(w http.ResponseWriter, r *http.Request) {
	id, err := parsePathID(w, s, r, "id", "a session id must be a number")
	if err != nil {
		return
	}

	query := r.URL.Query()
	var params gen.ListImportUnitsParams
	if raw := query.Get("decision"); raw != "" {
		decision := gen.ListImportUnitsParamsDecision(raw)
		params.Decision = &decision
	}
	if raw := query.Get("after_id"); raw != "" {
		afterID, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			s.badRequest(w, "after_id must be a number")
			return
		}
		params.AfterId = &afterID
	}
	if raw := query.Get("limit"); raw != "" {
		limit, err := strconv.Atoi(raw)
		if err != nil {
			s.badRequest(w, "limit must be a number")
			return
		}
		params.Limit = &limit
	}
	s.ListImportUnits(w, r, id, params)
}

const (
	importSessionsDefaultLimit = 50
	importSessionsMaxLimit     = 200
)

// ListImportSessions pages sessions newest first, optionally by state; any authenticated caller, since a session has no per-category visibility.
func (s *Server) ListImportSessions(w http.ResponseWriter, r *http.Request, params gen.ListImportSessionsParams) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if s.importSessions == nil {
		s.unavailable(w, "import sessions are not available")
		return
	}

	filterState := ""
	if params.State != nil {
		filterState = string(*params.State)
	}
	listQuery := ImportSessionQuery{
		State: filterState, IncludeDismissed: params.IncludeDismissed != nil && *params.IncludeDismissed,
		Attention: params.Attention != nil && *params.Attention, Limit: importSessionsDefaultLimit,
	}
	if params.Limit != nil {
		listQuery.Limit = min(*params.Limit, importSessionsMaxLimit)
	}
	if params.BeforeId != nil && params.BeforeStartedAt != nil {
		listQuery.HasCursor, listQuery.BeforeID = true, *params.BeforeId
		listQuery.BeforeStartedAt = time.Unix(*params.BeforeStartedAt, 0)
	}
	rows, err := s.importSessions.ListImportSessions(r.Context(), listQuery)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	views := make([]gen.ImportSession, len(rows))
	for i, row := range rows {
		views[i] = importSessionView(row)
	}
	writeJSON(w, s.logger, http.StatusOK, views)
}

// GetImportSession answers one session by id.
func (s *Server) GetImportSession(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if s.importSessions == nil {
		s.unavailable(w, "import sessions are not available")
		return
	}

	row, err := s.importSessions.GetImportSession(r.Context(), id)
	if errors.Is(err, sql.ErrNoRows) {
		s.notFound(w, "no such import session")
		return
	}
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, importSessionView(row))
}

// CancelImportSession asks a running session to stop. Administrator only,
// the same trust boundary InspectImport itself already carries.
func (s *Server) CancelImportSession(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if s.importSessions == nil {
		s.unavailable(w, "import sessions are not available")
		return
	}

	err := s.importSessions.CancelImportSession(r.Context(), id)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		s.notFound(w, "no such import session")
	case errors.Is(err, ErrImportSessionNotRunning):
		writeProblem(w, s.logger, http.StatusConflict, TypeConflict, "Not running", "this session is not currently running")
	case err != nil:
		writeError(w, s.logger, err)
	default:
		w.WriteHeader(http.StatusAccepted)
	}
}

// DismissImportSession hides a finished session from the Import screen.
// Administrator only, like every other write on a session.
func (s *Server) DismissImportSession(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if s.importSessions == nil {
		s.unavailable(w, "import sessions are not available")
		return
	}

	err := s.importSessions.DismissImportSession(r.Context(), id)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		s.notFound(w, "no such import session")
	case errors.Is(err, ErrImportSessionNotFinished):
		writeProblem(w, s.logger, http.StatusConflict, TypeConflict,
			"Still running", "a session is dismissed once it has finished")
	case err != nil:
		writeError(w, s.logger, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// DismissFinishedImportSessions hides every stopped import that holds nothing for review, so a long list clears in one
// click. Administrator only.
func (s *Server) DismissFinishedImportSessions(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if s.importSessions == nil {
		s.unavailable(w, "import sessions are not available")
		return
	}
	count, err := s.importSessions.DismissFinishedImportSessions(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, gen.DismissedImportSessions{Count: count})
}

// RevertImportSession undoes every file a session placed. Administrator
// only, the same trust boundary CancelImportSession itself already carries.
func (s *Server) RevertImportSession(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if s.importSessions == nil {
		s.unavailable(w, "import sessions are not available")
		return
	}

	var body gen.RevertImportSessionJSONRequestBody
	if r.ContentLength != 0 {
		if !s.decodeBody(w, r, maxImportBody, &body, "the request body could not be read") {
			return
		}
	}
	// Absent means the library's own recycling bin retention.
	retainHours := derefOr(body.RecycleRetainHours, 0)

	result, err := s.importSessions.RevertImportSession(r.Context(), id, retainHours)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		s.notFound(w, "no such import session")
	case errors.Is(err, ErrImportSessionPlacing):
		writeProblem(w, s.logger, http.StatusConflict, TypeConflict,
			"Still placing", "files of this session are still being placed; revert it when that has finished")
	case errors.Is(err, ErrImportSessionNotRevertible):
		writeProblem(w, s.logger, http.StatusConflict, TypeConflict,
			"Not revertible", "this session cannot be reverted from its current state")
	case err != nil:
		writeError(w, s.logger, err)
	default:
		writeJSON(w, s.logger, http.StatusOK, importRevertResultView(result))
	}
}

// AssignImportSessionCategory gives a session a destination category and
// places everything it already decided COMMIT. Administrator only, the same
// trust boundary CancelImportSession/RevertImportSession already carry.
func (s *Server) AssignImportSessionCategory(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if s.importSessions == nil {
		s.unavailable(w, "import sessions are not available")
		return
	}

	var body gen.AssignImportSessionCategoryJSONRequestBody
	if !s.decodeBody(w, r, maxImportBody, &body, "category_id is required") {
		return
	}

	result, err := s.importSessions.AssignImportCategory(r.Context(), id, body.CategoryId)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		s.notFound(w, "no such import session")
	case errors.Is(err, ErrImportSessionCategoryAlreadySet):
		writeProblem(w, s.logger, http.StatusConflict, TypeConflict,
			"Already has a category", "this session already has a category")
	case errors.Is(err, ErrImportSessionReverted):
		writeProblem(w, s.logger, http.StatusConflict, TypeConflict,
			"Reverted", "this session was reverted; nothing further can be placed into it")
	case err != nil:
		writeError(w, s.logger, err)
	default:
		writeJSON(w, s.logger, http.StatusAccepted, gen.ImportPlacementQueued{JobId: result.JobID, AlreadyQueued: result.AlreadyQueued})
	}
}

// CommitHeldImportUnits commits the units a session held for review, all or
// a chosen subset. Administrator only, the same trust boundary
// CommitImportUnit already carries.
func (s *Server) CommitHeldImportUnits(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if s.importSessions == nil {
		s.unavailable(w, "import sessions are not available")
		return
	}

	// The body is optional: no body at all means "commit every held unit".
	var body gen.CommitHeldImportUnitsJSONRequestBody
	if r.Body != nil {
		if err := decodeOptionalJSONBody(w, r, &body, maxImportBody); err != nil {
			s.badRequest(w, "the request body could not be read")
			return
		}
	}
	var unitIDs []int64
	if body.UnitIds != nil {
		unitIDs = *body.UnitIds
	}
	choice := ImportChoice{
		CategoryID: derefOr(body.CategoryId, 0), Source: string(derefOr(body.Source, "")),
		Provider: derefOr(body.Provider, ""), ExternalID: derefOr(body.ExternalId, ""), ExcludedIDs: derefOr(body.ExcludedIds, nil),
	}
	if body.Monitor != nil {
		choice.Monitor = *body.Monitor
	}
	for _, row := range derefOr(body.Monitors, nil) {
		if choice.Monitors == nil {
			choice.Monitors = map[int64]string{}
		}
		choice.Monitors[row.UnitId] = row.Monitor
	}
	if (choice.Provider == "") != (choice.ExternalID == "") {
		s.badRequest(w, "provider and external_id are both needed")
		return
	}

	result, err := s.importSessions.CommitHeldImportUnits(r.Context(), id, unitIDs, choice)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		s.notFound(w, "no such import session")
	case errors.Is(err, ErrImportSessionHasNoCategory):
		writeProblem(w, s.logger, http.StatusConflict, TypeConflict,
			"No category", "this session has no category yet; assign one before committing")
	case errors.Is(err, ErrImportSessionReverted):
		writeProblem(w, s.logger, http.StatusConflict, TypeConflict,
			"Reverted", "this session was reverted; nothing further can be placed into it")
	case err != nil:
		writeError(w, s.logger, err)
	default:
		writeJSON(w, s.logger, http.StatusAccepted, gen.ImportPlacementQueued{JobId: result.JobID, AlreadyQueued: result.AlreadyQueued})
	}
}

// CommitImportUnit force-commits one QUEUE-decision unit by hand ("commit
// what was held"). Administrator only, the same trust boundary
// RevertImportSession already carries.
func (s *Server) CommitImportUnit(w http.ResponseWriter, r *http.Request, id, unitID int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if s.importSessions == nil {
		s.unavailable(w, "import sessions are not available")
		return
	}

	var as *ImportIdentity
	var body gen.CommitImportUnitJSONRequestBody
	err := decodeOptionalJSONBody(w, r, &body, maxImportBody)
	provider, external := derefOr(body.Provider, ""), derefOr(body.ExternalId, "")
	switch {
	case err != nil:
		s.badRequest(w, "the request body could not be read")
		return
	case provider == "" && external == "": // no identity: the unit's own top candidate
	case provider == "" || external == "":
		s.badRequest(w, "provider and external_id are both needed")
		return
	default:
		as = &ImportIdentity{Provider: provider, ExternalID: external}
	}
	choice := ImportChoice{Source: string(derefOr(body.Source, ""))}
	if body.Monitor != nil {
		choice.Monitor = *body.Monitor
	}
	if body.Pairs != nil && len(*body.Pairs) > 0 {
		if as == nil || body.ReleaseId == nil || *body.ReleaseId == "" {
			s.badRequest(w, "pairs need the album and the release they are of")
			return
		}
		as.Pairs, as.ReleaseID = *body.Pairs, *body.ReleaseId
	}

	row, err := s.importSessions.CommitImportUnit(r.Context(), id, unitID, as, choice)
	s.writeImportUnit(w, row, err)
}

// DismissImportUnit implements POST /import/sessions/{id}/units/{unitId}/dismiss.
func (s *Server) DismissImportUnit(w http.ResponseWriter, r *http.Request, id, unitID int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if s.importSessions == nil {
		s.unavailable(w, "import sessions are not available")
		return
	}
	row, err := s.importSessions.DismissImportUnit(r.Context(), id, unitID)
	s.writeImportUnit(w, row, err)
}

// PairImportUnit implements POST /import/sessions/{id}/units/{unitId}/pairing.
func (s *Server) PairImportUnit(w http.ResponseWriter, r *http.Request, id, unitID int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if s.importSessions == nil {
		s.unavailable(w, "import sessions are not available")
		return
	}
	var body gen.PairImportUnitJSONRequestBody
	if err := decodeOptionalJSONBody(w, r, &body, maxImportBody); err != nil {
		s.badRequest(w, "the request body could not be read")
		return
	}
	var as *ImportIdentity
	if body.Provider != nil && body.ExternalId != nil && *body.Provider != "" && *body.ExternalId != "" {
		as = &ImportIdentity{Provider: *body.Provider, ExternalID: *body.ExternalId}
	}
	pairing, err := s.importSessions.PairImportUnit(r.Context(), id, unitID, as, body.Fingerprint != nil && *body.Fingerprint)
	if err != nil {
		s.writeImportUnit(w, ImportUnitRow{}, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, pairing)
}

// MoveImportUnit implements POST /import/sessions/{id}/units/{unitId}/library.
func (s *Server) MoveImportUnit(w http.ResponseWriter, r *http.Request, id, unitID int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if s.importSessions == nil {
		s.unavailable(w, "import sessions are not available")
		return
	}
	var body gen.MoveImportUnitJSONRequestBody
	if !s.decodeBody(w, r, maxImportBody, &body, "category_id is required") {
		return
	}
	if body.CategoryId <= 0 {
		s.badRequest(w, "category_id is required")
		return
	}
	row, err := s.importSessions.MoveImportUnit(r.Context(), id, unitID, body.CategoryId)
	s.writeImportUnit(w, row, err)
}

// quoted is " \"title\"", or nothing for no title.
func quoted(title string) string {
	if title == "" {
		return ""
	}
	return fmt.Sprintf(" %q", title)
}

// writeImportUnit answers what a hand-made change to one unit came to.
func (s *Server) writeImportUnit(w http.ResponseWriter, row ImportUnitRow, err error) {
	var other ImportUnitOtherType
	var taken ImportDestinationTaken
	switch {
	case errors.As(err, &taken):
		writeProblem(w, s.logger, http.StatusConflict, TypeConflict, "Destination exists",
			fmt.Sprintf("a file is already at %s; nothing was overwritten", taken.Path))
	case errors.As(err, &other):
		writeProblem(w, s.logger, http.StatusConflict, TypeConflict, "Another media type", fmt.Sprintf(
			"this reads best as %s%s; send it to a library of that type and confirm it there, or use Identify as",
			other.MediaType, quoted(other.Title)))
	case errors.Is(err, sql.ErrNoRows):
		s.notFound(w, "no such import session or unit")
	case errors.Is(err, ErrImportUnitNotQueued):
		writeProblem(w, s.logger, http.StatusConflict, TypeConflict,
			"Not queued", "this unit is not currently queued for review")
	case errors.Is(err, ErrImportUnitHasNoCandidate):
		writeProblem(w, s.logger, http.StatusConflict, TypeConflict,
			"No candidate", "identification found nothing to commit for this unit")
	case errors.Is(err, ErrImportSessionHasNoCategory):
		writeProblem(w, s.logger, http.StatusConflict, TypeConflict,
			"No category", "this session has no category yet; assign one first")
	case errors.Is(err, ErrImportSessionReverted):
		writeProblem(w, s.logger, http.StatusConflict, TypeConflict,
			"Reverted", "this session was reverted; nothing further can be placed into it")
	case errors.Is(err, ErrImportUnitChanged):
		writeProblem(w, s.logger, http.StatusConflict, TypeConflict,
			"Changed", "this unit's own files no longer match what was inspected")
	case errors.Is(err, ErrNoPlacement):
		writeProblem(w, s.logger, http.StatusConflict, TypeConflict,
			"No writable root", "this unit's own category has no writable root folder to place it under")
	case errors.Is(err, ErrBlockedContent):
		writeProblem(w, s.logger, http.StatusConflict, TypeConflict,
			"Blocked", "this content is blocked and cannot be committed")
	case err != nil:
		writeError(w, s.logger, err)
	default:
		writeJSON(w, s.logger, http.StatusOK, importUnitView(row))
	}
}

func importRevertResultView(result ImportRevertResult) gen.ImportRevertResult {
	paths := result.RecycledPaths
	if paths == nil {
		paths = []string{}
	}
	return gen.ImportRevertResult{
		UnitsReverted: result.UnitsReverted, WorksDeleted: result.WorksDeleted,
		EditionsDeleted: result.EditionsDeleted, RecycledPaths: paths,
		RestoredPaths: nonNil(result.RestoredPaths), NotRestoredPaths: nonNil(result.NotRestoredPaths),
	}
}

// ListImportUnits returns one page of a session's units, cursor-paginated by
// id (the same plain ascending cursor /blocked already uses).
func (s *Server) ListImportUnits(w http.ResponseWriter, r *http.Request, id int64, params gen.ListImportUnitsParams) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if s.importSessions == nil {
		s.unavailable(w, "import sessions are not available")
		return
	}

	if _, err := s.importSessions.GetImportSession(r.Context(), id); errors.Is(err, sql.ErrNoRows) {
		s.notFound(w, "no such import session")
		return
	} else if err != nil {
		writeError(w, s.logger, err)
		return
	}

	filterDecision := ""
	if params.Decision != nil {
		filterDecision = string(*params.Decision)
	}
	afterID := int64(0)
	if params.AfterId != nil {
		afterID = *params.AfterId
	}
	limit := 50
	if params.Limit != nil {
		limit = paginate.ClampLimit(*params.Limit)
	}

	rows, err := s.importSessions.ListImportUnits(r.Context(), id, filterDecision, afterID, limit)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	views := make([]gen.ImportUnit, len(rows))
	for i, row := range rows {
		views[i] = importUnitView(row)
	}
	writeJSON(w, s.logger, http.StatusOK, views)
}

func importSessionView(row ImportSessionRow) gen.ImportSession {
	view := gen.ImportSession{
		Id: row.ID, SourcePath: row.SourcePath, Origin: gen.ImportSessionOrigin(row.Origin),
		CategoryId: row.CategoryID, State: gen.ImportSessionState(row.State),
		Threshold: float32(row.Threshold), UnitsTotal: row.UnitsTotal,
		UnitsCommitted: row.UnitsCommitted, UnitsWaiting: row.UnitsWaiting, UnitsQueued: row.UnitsQueued,
		UnitsIdentifying: row.UnitsIdentifying,
		UnitsSkipped:     row.UnitsSkipped, UnitsFailed: row.UnitsFailed,
		UnitsEstimated: row.UnitsEstimated,
		BytesImported:  row.BytesImported, StartedAt: row.StartedAt,
	}
	if row.FinishedAt != nil {
		view.FinishedAt = row.FinishedAt
	}
	if row.Error != "" {
		view.Error = &row.Error
	}
	if row.DismissedAt != nil {
		view.DismissedAt = row.DismissedAt
	}
	if len(row.LibraryIDs) > 0 {
		view.LibraryIds = &row.LibraryIDs
	}
	if row.UnitsUnassigned > 0 {
		view.UnitsUnassigned = &row.UnitsUnassigned
	}
	return view
}

func importUnitView(row ImportUnitRow) gen.ImportUnit {
	signals := make([]gen.ImportEvidenceSignal, len(row.Evidence.Signals))
	for i, s := range row.Evidence.Signals {
		view := gen.ImportEvidenceSignal{Kind: s.Kind}
		if s.Detail != "" {
			view.Detail = &s.Detail
		}
		signals[i] = view
	}
	candidates := make([]gen.ImportCandidate, len(row.Candidates))
	for i, c := range row.Candidates {
		view := gen.ImportCandidate{Strategy: c.Strategy, Confidence: float32(c.Confidence)}
		if c.WorkID != nil {
			view.WorkId = c.WorkID
		}
		if c.Provider != "" {
			view.Provider = &c.Provider
		}
		if c.ExternalID != "" {
			view.ExternalId = &c.ExternalID
		}
		if len(c.Evidence) > 0 {
			evidence := toEvidenceViews(c.Evidence)
			view.Evidence = &evidence
		}
		if len(c.Why) > 0 {
			why := make([]gen.MatchComparison, len(c.Why))
			for at, compared := range c.Why {
				why[at] = gen.MatchComparison{Kind: compared.Kind, Agreement: float32(compared.Agreement)}
			}
			view.Why = &why
		}
		if c.Against != "" {
			view.Against = &c.Against
		}
		candidates[i] = view
	}

	view := gen.ImportUnit{
		Id: row.ID, SessionId: row.SessionID, RelPath: row.RelPath,
		Shape: gen.ImportUnitShape(row.Shape), FileCount: row.FileCount, Bytes: row.Bytes,
		Confidence: float32(row.Confidence), Decision: gen.ImportUnitDecision(row.Decision),
		Evidence:   &gen.ImportEvidence{Signals: &signals, Ambiguous: &row.Evidence.Ambiguous},
		Candidates: &candidates,
	}
	if row.FileName != "" {
		view.FileName = &row.FileName
	}
	if row.Quality != "" {
		view.Quality = &row.Quality
	}
	if len(row.Languages) > 0 {
		view.Languages = &row.Languages
	}
	if row.WorkID != nil {
		view.WorkId = row.WorkID
	}
	if row.EditionID != nil {
		view.EditionId = row.EditionID
	}
	view.CategoryId = row.CategoryID
	if len(row.TransferMethods) > 0 {
		methods := make([]gen.TransferMethodCount, len(row.TransferMethods))
		for i, m := range row.TransferMethods {
			methods[i] = gen.TransferMethodCount{Method: gen.TransferMethod(m.Method), Files: m.Files}
		}
		view.TransferMethods = &methods
	}
	if row.Reason != "" {
		view.Reason = &row.Reason
	}
	return view
}
