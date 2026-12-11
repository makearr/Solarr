package apiserver

import (
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/api/authz"
	"github.com/makearr/Solarr/internal/db/settings"
)

// ListTags answers the tag tree, one genre tree's when asked for one.
func (s *Server) ListTags(w http.ResponseWriter, r *http.Request, params gen.ListTagsParams) {
	if s.workEditor == nil {
		writeProblem(w, s.logger, http.StatusServiceUnavailable, TypeUnavailable, "Unavailable", "tags are not available")
		return
	}
	rows, err := s.workEditor.TagTree(r.Context(), derefOr(params.GenreTree, "*"))
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	nodes := make([]gen.TagNode, len(rows))
	for i, row := range rows {
		nodes[i] = tagNode(row)
	}
	writeJSON(w, s.logger, http.StatusOK, nodes)
}

func tagNode(row TagRow) gen.TagNode {
	node := gen.TagNode{Id: row.ID, Name: row.Name, GenreTree: row.GenreTree, Source: row.Source, Works: row.Works, Aliases: row.Aliases}
	if node.Aliases == nil {
		node.Aliases = []string{}
	}
	if row.ParentID != 0 {
		node.ParentId = &row.ParentID
	}
	return node
}

// CreateTag adds a tag; tags are shared by every library, so only an administrator may.
func (s *Server) CreateTag(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdministrator(w, r) || !s.tagsAvailable(w) {
		return
	}
	var body gen.CreateTagJSONRequestBody
	if !s.decodeBody(w, r, maxImportBody, &body, "the request body could not be read") || !s.tagNamed(w, body.Name) {
		return
	}
	row, err := s.workEditor.CreateTag(r.Context(), strings.TrimSpace(body.Name), body.GenreTree, derefOr(body.ParentId, 0))
	if err != nil {
		s.writeWorkEditError(w, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, tagNode(row))
}

// EditTag renames a tag and places it in its genre tree's tree; administrator only.
func (s *Server) EditTag(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) || !s.tagsAvailable(w) {
		return
	}
	var body gen.EditTagJSONRequestBody
	if !s.decodeBody(w, r, maxImportBody, &body, "the request body could not be read") || !s.tagNamed(w, body.Name) {
		return
	}
	if err := s.workEditor.EditTag(r.Context(), id, strings.TrimSpace(body.Name), derefOr(body.ParentId, 0)); err != nil {
		s.writeWorkEditError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// MergeTag folds one tag into another; administrator only.
func (s *Server) MergeTag(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) || !s.tagsAvailable(w) {
		return
	}
	var body gen.MergeTagJSONRequestBody
	if !s.decodeBody(w, r, maxImportBody, &body, "the request body could not be read") {
		return
	}
	if err := s.workEditor.MergeTag(r.Context(), id, body.IntoId); err != nil {
		s.writeWorkEditError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// DeleteTag removes a tag from every work; administrator only.
func (s *Server) DeleteTag(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) || !s.tagsAvailable(w) {
		return
	}
	if err := s.workEditor.DeleteTag(r.Context(), id); err != nil {
		s.writeWorkEditError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// withTagID reads the path's tag id before the handler runs.
func (s *Server) withTagID(handler func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if id, ok := s.workIDParam(w, r); ok {
			handler(w, r, id)
		}
	}
}

// tagNamed refuses a blank tag name with 400.
func (s *Server) tagNamed(w http.ResponseWriter, name string) bool {
	if strings.TrimSpace(name) == "" {
		writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "Bad request", "a tag needs a name")
		return false
	}
	return true
}

func (s *Server) tagsAvailable(w http.ResponseWriter) bool {
	if s.workEditor == nil {
		writeProblem(w, s.logger, http.StatusServiceUnavailable, TypeUnavailable, "Unavailable", "tags are not available")
		return false
	}
	return true
}

// parseTagChips reads a list's tag chips, "12,-7": tags a work must carry and tags it must not.
func parseTagChips(chips string) (carry, without []int64, err error) {
	for field := range strings.SplitSeq(chips, ",") {
		if field = strings.TrimSpace(field); field == "" {
			continue
		}
		id, err := strconv.ParseInt(field, 10, 64)
		if err != nil || id == 0 {
			return nil, nil, ErrInvalidChoice
		}
		if id < 0 {
			without = append(without, -id)
		} else {
			carry = append(carry, id)
		}
	}
	return carry, without, nil
}

func (s *Server) routeListLibraryTags(w http.ResponseWriter, r *http.Request) {
	if id, ok := s.workIDParam(w, r); ok {
		s.ListLibraryTags(w, r, id, gen.ListLibraryTagsParams{WholeLibrary: boolParam(r, "whole_library")})
	}
}

// boolParam reads a true/false query parameter; absent is nil.
func boolParam(r *http.Request, name string) *bool {
	if !r.URL.Query().Has(name) {
		return nil
	}
	value := r.URL.Query().Get(name) == "true"
	return &value
}

// ListLibraryTags answers the tags a library's works carry, for its list's tag filter.
func (s *Server) ListLibraryTags(w http.ResponseWriter, r *http.Request, id int64, params gen.ListLibraryTagsParams) {
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	if !s.tagsAvailable(w) {
		return
	}
	_, categoryIDs, err := s.libraryVisibility(access, &id, derefOr(params.WholeLibrary, false), settings.PermissionRead)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	rows, err := s.libraryTags.rows(s.wall.Now(), categoryIDs, func() ([]TagRow, error) {
		return s.workEditor.LibraryTags(r.Context(), categoryIDs)
	})
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	nodes := make([]gen.TagNode, len(rows))
	for i, row := range rows {
		nodes[i] = tagNode(row)
	}
	writeJSON(w, s.logger, http.StatusOK, nodes)
}

// libraryTagTTL bounds how stale a tag filter's counts are: counting them takes seconds on a large library.
const libraryTagTTL = 30 * time.Second

// libraryTagCache keeps the last answer per set of libraries; one lock also makes concurrent askers wait for one count.
type libraryTagCache struct {
	mu      sync.Mutex
	entries map[string]libraryTagEntry
}

type libraryTagEntry struct {
	rows []TagRow
	at   time.Time
}

func (c *libraryTagCache) rows(now time.Time, categoryIDs []int64, count func() ([]TagRow, error)) ([]TagRow, error) {
	var key strings.Builder
	for _, id := range categoryIDs {
		key.WriteString(strconv.FormatInt(id, 10))
		key.WriteByte(',')
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if entry, ok := c.entries[key.String()]; ok && now.Sub(entry.at) < libraryTagTTL {
		return entry.rows, nil
	}
	rows, err := count()
	if err != nil {
		return nil, err
	}
	if c.entries == nil {
		c.entries = map[string]libraryTagEntry{}
	}
	c.entries[key.String()] = libraryTagEntry{rows: rows, at: now}
	return rows, nil
}
