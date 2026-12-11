package apiserver

import (
	"context"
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
	rows, err := s.libraryTags.rows(r.Context(), s.wall.Now(), categoryIDs, func(ctx context.Context) ([]TagRow, error) {
		return s.workEditor.LibraryTags(ctx, categoryIDs)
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

// libraryTagTTL is how long a tag filter's counts are fresh: counting them takes seconds on a large library. A stale
// answer is still served at once while a new count runs behind it.
const libraryTagTTL = 30 * time.Second

// libraryTagCache keeps the last answer per set of libraries.
type libraryTagCache struct {
	mu         sync.Mutex
	entries    map[string]libraryTagEntry
	refreshing map[string]bool
}

type libraryTagEntry struct {
	rows []TagRow
	at   time.Time
}

// rows answers from the cache when it holds the set: fresh, or stale with a refresh started once. The first ask of a
// set counts in the request.
func (c *libraryTagCache) rows(ctx context.Context, now time.Time, categoryIDs []int64, count func(context.Context) ([]TagRow, error)) ([]TagRow, error) {
	var builder strings.Builder
	for _, id := range categoryIDs {
		builder.WriteString(strconv.FormatInt(id, 10))
		builder.WriteByte(',')
	}
	key := builder.String()
	c.mu.Lock()
	entry, held := c.entries[key]
	if held && now.Sub(entry.at) >= libraryTagTTL && !c.refreshing[key] {
		if c.refreshing == nil {
			c.refreshing = map[string]bool{}
		}
		c.refreshing[key] = true
		go c.refresh(context.WithoutCancel(ctx), now, key, count)
	}
	c.mu.Unlock()
	if held {
		return entry.rows, nil
	}
	rows, err := count(ctx)
	if err != nil {
		return nil, err
	}
	c.store(key, now, rows)
	return rows, nil
}

func (c *libraryTagCache) refresh(ctx context.Context, now time.Time, key string, count func(context.Context) ([]TagRow, error)) {
	rows, err := count(ctx)
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.refreshing, key)
	if err == nil {
		c.put(key, now, rows)
	}
}

func (c *libraryTagCache) store(key string, now time.Time, rows []TagRow) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.put(key, now, rows)
}

func (c *libraryTagCache) put(key string, now time.Time, rows []TagRow) {
	if c.entries == nil {
		c.entries = map[string]libraryTagEntry{}
	}
	c.entries[key] = libraryTagEntry{rows: rows, at: now}
}
