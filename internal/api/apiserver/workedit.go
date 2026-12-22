package apiserver

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/api/authz"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/jobs"
)

// ErrInvalidWorkEdit marks an edit that names something that does not exist; the answer is 400.
var ErrInvalidWorkEdit = errors.New("apiserver: invalid work edit")

// ErrTagNameTaken marks a rename onto a name another tag has; the answer is 409.
var ErrTagNameTaken = errors.New("apiserver: tag name taken")

// ErrTagMove marks a tag put under another genre tree's or its own subtree; the answer is 409.
var ErrTagMove = errors.New("apiserver: a tag moves only within its genre tree, never under itself")

// ErrTagBlocked is a tag created that an administrator blocked.
var ErrTagBlocked = errors.New("apiserver: that tag is blocked")

// TagRow is one tag of the tree; ParentID 0 is the top of its genre tree, Genre tree "" a free label.
type TagRow struct {
	ID        int64
	Name      string
	ParentID  int64
	GenreTree string
	Source    string
	Works     int64
	Aliases   []string
}

// WorkEditRow is an album's Edit dialog: its monitoring, its own quality profile (nil is the library's) and the
// tags a person assigned.
type WorkEditRow struct {
	Monitored bool
	ProfileID *int64
	// TargetID is the work's own quality target, nil for its library's.
	TargetID *int64
	Tags     []string
	// Fields are the type's editable facets the user set, by facet key; "" returns one to its sources.
	Fields map[string]string
	// RootFolderIDs are the roots holding the work's files; read only.
	RootFolderIDs []int64
}

// WorkEditor reads and writes the Edit dialog. Defined here and implemented by the caller.
type WorkEditor interface {
	// GetWorkEdit answers a missing work id with an error wrapping sql.ErrNoRows.
	GetWorkEdit(ctx context.Context, workID int64) (WorkEditRow, error)
	// SaveWorkEdit answers a missing work id with an error wrapping sql.ErrNoRows and an unknown profile with
	// ErrInvalidWorkEdit.
	SaveWorkEdit(ctx context.Context, workID int64, edit WorkEditRow) error
	// LibraryTags answers the tags the libraries' works carry, with how many carry each or one below it.
	LibraryTags(ctx context.Context, categoryIDs []int64) ([]TagRow, error)
	// TagTree answers the tags of a genre tree, "*" for every one and the free labels.
	TagTree(ctx context.Context, genreTree string) ([]TagRow, error)
	// CreateTag answers a taken name with ErrTagNameTaken, a parent of another genre tree with ErrTagMove.
	CreateTag(ctx context.Context, name, genreTree string, parentID int64) (TagRow, error)
	// EditTag renames and places a tag; a missing id wraps sql.ErrNoRows.
	EditTag(ctx context.Context, id int64, name string, parentID int64) error
	// MergeTag folds one tag into another of its genre tree.
	MergeTag(ctx context.Context, fromID, intoID int64) error
	// DeleteTag removes the tag from every work; a missing id wraps sql.ErrNoRows.
	DeleteTag(ctx context.Context, id int64) error
	// WorksCarryingAnyTag answers which of the works carry one of the tags or one below it.
	WorksCarryingAnyTag(ctx context.Context, workIDs, tagIDs []int64) (map[int64]bool, error)
	// WorksHeldFromViewer answers which of the works an account's age limit keeps from it.
	WorksHeldFromViewer(ctx context.Context, workIDs []int64, limit ViewerAge) (map[int64]bool, error)
	// BlockTag removes the tag from every work and refuses it from then on; at is when.
	BlockTag(ctx context.Context, id, at int64) error
	// BlockedTags lists what was blocked.
	BlockedTags(ctx context.Context) ([]BlockedTagRow, error)
	// UnblockTag lets the tag be created again.
	UnblockTag(ctx context.Context, name, genreTree string) error
	// BulkEdit applies change to every work the selection matches and answers how many matched; preview changes nothing.
	BulkEdit(ctx context.Context, selection BulkSelection, change BulkEditChange, preview bool) (int64, error)
}

// BlockedTagRow is a tag an administrator blocked.
type BlockedTagRow struct {
	Name, GenreTree string
	BlockedAt       int64
}

// BulkEditChange is what a bulk edit changes: nil Monitored, false SetProfile and empty tag lists leave a thing alone.
type BulkEditChange struct {
	Monitored  *bool
	SetProfile bool
	ProfileID  *int64
	AddTags    []string
	RemoveTags []string
	// Fields are editable facets to set; MonitorOption, with Specials, is one of the type's options applied last.
	Fields        map[string]string
	MonitorOption string
	Specials      bool
}

func (s *Server) workIDParam(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "Bad request", "a work id must be a number")
		return 0, false
	}
	return id, true
}

// GetWorkEdit answers what an album's Edit dialog opens with.
func (s *Server) GetWorkEdit(w http.ResponseWriter, r *http.Request, id int64) {
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	if s.workDetail == nil || s.workEditor == nil {
		writeProblem(w, s.logger, http.StatusServiceUnavailable, TypeUnavailable, "Unavailable", "editing is not available")
		return
	}
	if !s.workPermitted(w, r, access, id, settings.PermissionRead) {
		return
	}
	row, err := s.workEditor.GetWorkEdit(r.Context(), id)
	if err != nil {
		s.writeWorkEditError(w, err)
		return
	}
	roots := row.RootFolderIDs
	if roots == nil {
		roots = []int64{}
	}
	view := gen.WorkEdit{Monitored: row.Monitored, ProfileId: row.ProfileID, TargetId: row.TargetID, Tags: row.Tags, RootFolderIds: &roots}
	if len(row.Fields) > 0 {
		view.Fields = &row.Fields
	}
	writeJSON(w, s.logger, http.StatusOK, view)
}

// SaveWorkEdit applies an album's Edit dialog in one call.
func (s *Server) SaveWorkEdit(w http.ResponseWriter, r *http.Request, id int64) {
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	if s.workDetail == nil || s.workEditor == nil {
		writeProblem(w, s.logger, http.StatusServiceUnavailable, TypeUnavailable, "Unavailable", "editing is not available")
		return
	}
	var body gen.SaveWorkEditJSONRequestBody
	if !s.decodeBody(w, r, maxImportBody, &body, "the request body could not be read") {
		return
	}
	if !s.workPermitted(w, r, access, id, actionLevels[actionEditWork]) {
		return
	}
	edit := WorkEditRow{Monitored: body.Monitored, ProfileID: body.ProfileId, TargetID: body.TargetId, Tags: body.Tags, Fields: derefOr(body.Fields, nil)}
	if err := s.workEditor.SaveWorkEdit(r.Context(), id, edit); err != nil {
		s.writeWorkEditError(w, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, body)
}

func (s *Server) writeWorkEditError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrInvalidWorkEdit):
		writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "Bad request", err.Error())
	case errors.Is(err, ErrTagNameTaken):
		writeProblem(w, s.logger, http.StatusConflict, TypeConflict, "Conflict", "another tag already has that name")
	case errors.Is(err, ErrTagBlocked):
		writeProblem(w, s.logger, http.StatusConflict, TypeConflict, "Conflict", "that tag is blocked; unblock it first")
	case errors.Is(err, ErrTagMove):
		writeProblem(w, s.logger, http.StatusConflict, TypeConflict, "Conflict", "a tag moves only within its genre tree, never under itself")
	case errors.Is(err, sql.ErrNoRows):
		writeProblem(w, s.logger, http.StatusNotFound, TypeNotFound, "Not found", "no such work")
	default:
		writeError(w, s.logger, err)
	}
}

// BulkEditWorks is the Edit dialog over a selection; it needs the same permission as monitoring one album.
func (s *Server) BulkEditWorks(w http.ResponseWriter, r *http.Request) {
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	if s.workEditor == nil {
		writeProblem(w, s.logger, http.StatusServiceUnavailable, TypeUnavailable, "Unavailable", "editing is not available")
		return
	}
	var body gen.BulkEditWorksJSONBody
	if !s.decodeBody(w, r, maxImportBody, &body, "the request body could not be read") {
		return
	}
	rootFolderIDs, categoryIDs, err := s.sectionVisibility(access, body.CategoryId, derefOr(body.WholeLibrary, false), body.SectionId, actionLevels[actionEditWork])
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	selection := BulkSelection{
		RootFolderIDs: rootFolderIDs, CategoryIDs: categoryIDs, IDs: derefOr(body.Ids, nil), ExcludedIDs: derefOr(body.ExcludedIds, nil),
		Fresh: derefOr(body.Fresh, false), Wanted: derefOr(body.Wanted, false), CutoffUnmet: derefOr(body.CutoffUnmet, false),
		Where: derefOr(body.Where, ""), AboveRating: derefOr(body.AboveRating, false), OwnProfile: derefOr(body.OwnProfile, false), MediaType: derefOr(body.MediaType, ""),
		PersonID: derefOr(body.PersonId, 0), FavoriteUserID: favoriteViewer(body.Favorite, access),
	}
	selection.Watched, selection.WatchPairs = s.watchFilterOf(r.Context(), access, enumString(body.Watched))
	if selection.TagIDs, selection.ExcludedTagIDs, err = parseTagChips(derefOr(body.Tags, "")); err != nil {
		writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "Bad request", "tags must be tag ids, a negative one to leave out")
		return
	}
	change := BulkEditChange{
		Monitored: body.Monitored, AddTags: derefOr(body.AddTags, nil), RemoveTags: derefOr(body.RemoveTags, nil),
		Fields: derefOr(body.Fields, nil), MonitorOption: derefOr(body.MonitorOption, ""), Specials: derefOr(body.Specials, false),
	}
	if body.Profile != nil {
		change.SetProfile, change.ProfileID = true, body.Profile.Id
	}
	ctx, operation := r.Context(), (*jobs.Operation)(nil)
	if !derefOr(body.Preview, false) {
		ctx, operation = s.running.Begin(ctx, "Editing the selection", access.UserID())
		defer operation.End()
	}
	count, err := s.workEditor.BulkEdit(ctx, selection, change, derefOr(body.Preview, false))
	if err != nil {
		s.writeWorkEditError(w, err)
		return
	}
	result := gen.BulkResult{Count: count}
	if operation.Stopped() {
		result.Stopped = new(true)
	}
	writeJSON(w, s.logger, http.StatusOK, result)
}
