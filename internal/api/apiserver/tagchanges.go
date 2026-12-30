package apiserver

import (
	"context"
	"net/http"
	"slices"
	"strconv"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/db/settings"
)

// TagRunRow is what one run of the tag writer changed under one root folder.
type TagRunRow struct {
	ID, RootFolderID, Files, Fields, Undone, At int64
	RunID, Kind                                 string
}

// TagWriteRow is one value a run changed.
type TagWriteRow struct {
	ID, MediaObjectID          int64
	Path, Field, Before, After string
	Undone                     bool
	Replaced                   bool
}

// TagChanges reads the tag log and queues what a person asks to put back.
type TagChanges interface {
	TagRuns(ctx context.Context, rootFolderIDs []int64, beforeID int64, limit int) ([]TagRunRow, error)
	TagWeek(ctx context.Context, rootFolderIDs []int64) (fields, files int64, err error)
	TagWrites(ctx context.Context, runID string, rootFolderID, afterID int64, limit int) ([]TagWriteRow, error)
	QueueTagRestore(ctx context.Context, runID string, rootFolderID int64, files []int64, redo bool) error
}

const (
	tagRunPageLimit   = 50
	tagWritePageLimit = 200
)

// tagAccess is the roots the caller may act on at the permission, or an answered error.
func (s *Server) tagAccess(w http.ResponseWriter, r *http.Request, categoryID *int64, required settings.Permission) ([]int64, bool) {
	roots, ok := s.findingsAccess(w, r, categoryID, required)
	if ok && s.tagChanges == nil {
		s.unavailable(w, "tag changes are not available")
		return nil, false
	}
	return roots, ok
}

func (s *Server) pageCursor(w http.ResponseWriter, cursor *string) (int64, bool) {
	if derefOr(cursor, "") == "" {
		return 0, true
	}
	parsed, err := strconv.ParseInt(*cursor, 10, 64)
	if err != nil || parsed < 0 {
		s.badRequest(w, "cursor is not one this server gave")
		return 0, false
	}
	return parsed, true
}

// ListTagRuns answers a page of what the tag writer changed.
func (s *Server) ListTagRuns(w http.ResponseWriter, r *http.Request, params gen.ListTagRunsParams) {
	roots, ok := s.tagAccess(w, r, params.CategoryId, settings.PermissionRead)
	if !ok {
		return
	}
	before, ok := s.pageCursor(w, params.Cursor)
	if !ok {
		return
	}
	rows, err := s.tagChanges.TagRuns(r.Context(), roots, before, tagRunPageLimit)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	page := gen.TagRunPage{Items: []gen.TagRun{}}
	if page.WeekFields, page.WeekFiles, err = s.tagChanges.TagWeek(r.Context(), roots); err != nil {
		writeError(w, s.logger, err)
		return
	}
	paths := map[int64]string{}
	for _, root := range s.auth.Settings.Snapshot().RootFolders() {
		paths[root.ID] = root.Path
	}
	for _, row := range rows {
		page.Items = append(page.Items, gen.TagRun{
			Id: row.ID, RunId: row.RunID, RootFolderId: row.RootFolderID, RootFolder: paths[row.RootFolderID],
			Kind: gen.TagRunKind(row.Kind), Files: row.Files, Fields: row.Fields, Undone: row.Undone, At: row.At,
		})
	}
	if len(rows) == tagRunPageLimit {
		next := strconv.FormatInt(rows[len(rows)-1].ID, 10)
		page.NextCursor = &next
	}
	writeJSON(w, s.logger, http.StatusOK, page)
}

// ListTagWrites answers a page of one run's changes under one root folder.
func (s *Server) ListTagWrites(w http.ResponseWriter, r *http.Request, runID string, params gen.ListTagWritesParams) {
	roots, ok := s.tagAccess(w, r, nil, settings.PermissionRead)
	if !ok {
		return
	}
	if !slices.Contains(roots, params.RootFolderId) {
		s.notFound(w, "no such run")
		return
	}
	after, ok := s.pageCursor(w, params.Cursor)
	if !ok {
		return
	}
	rows, err := s.tagChanges.TagWrites(r.Context(), runID, params.RootFolderId, after, tagWritePageLimit)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	page := gen.TagWritePage{Items: []gen.TagWrite{}}
	for _, row := range rows {
		write := gen.TagWrite{
			Id: row.ID, MediaObjectId: row.MediaObjectID, Path: row.Path, Field: row.Field, Before: row.Before, After: row.After, Undone: row.Undone, Replaced: row.Replaced,
		}
		if work := s.workOfFile(r.Context(), row.MediaObjectID); work != 0 {
			write.WorkId = &work
		}
		page.Items = append(page.Items, write)
	}
	if len(rows) == tagWritePageLimit {
		next := strconv.FormatInt(rows[len(rows)-1].ID, 10)
		page.NextCursor = &next
	}
	writeJSON(w, s.logger, http.StatusOK, page)
}

// RestoreTags queues putting a run's earlier values back; manage access to the root folder.
func (s *Server) RestoreTags(w http.ResponseWriter, r *http.Request, runID string) {
	var body gen.TagRestoreRequest
	if !s.decodeBody(w, r, maxImportBody, &body, "the root folder is required") {
		return
	}
	if s.refusedInSafeMode(w) {
		return
	}
	roots, ok := s.tagAccess(w, r, nil, settings.PermissionManage)
	if !ok {
		return
	}
	if !slices.Contains(roots, body.RootFolderId) {
		s.notFound(w, "no such run")
		return
	}
	if err := s.tagChanges.QueueTagRestore(r.Context(), runID, body.RootFolderId, derefOr(body.MediaObjectIds, nil), derefOr(body.Redo, false)); err != nil {
		writeError(w, s.logger, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}
