package apiserver

import (
	"context"
	"database/sql"
	"errors"
	"net/http"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
)

// WorkMerger folds one work into another of its type (an album held twice).
type WorkMerger interface {
	// Suggestion answers the work id was found to be; false when none.
	Suggestion(ctx context.Context, id int64) (gen.WorkMergeSuggestion, bool, error)
	// Merge folds dropID into keepID, or with preview only says what would move. ErrMergeRefused for a work into itself
	// or into another type; sql.ErrNoRows for a missing work.
	Merge(ctx context.Context, dropID, keepID int64, preview bool) (gen.WorkMerge, error)
	// Absorbed lists the merges into the work that can still be undone, newest first.
	Absorbed(ctx context.Context, keepID int64) ([]gen.WorkMergeEntry, error)
	// Undo restores one logged merge into the work; ErrMergeRefused when it is not (or no longer) undoable.
	Undo(ctx context.Context, keepID, mergeID int64) error
	// Duplicates pages the pairs of a media type that may be one work, after the given work id.
	Duplicates(ctx context.Context, mediaType string, after int64, limit int) (gen.DuplicateWorkPage, error)
	// Settle merges each pair, or with separate remembers each as two works; a pair it cannot take is counted as failed.
	Settle(ctx context.Context, pairs []WorkPair, separate bool) (done, failed int64, err error)
}

// WorkPair is a work and the one it would be merged into.
type WorkPair struct{ WorkID, IntoWorkID int64 }

// maxSettledPairs is the most pairs one request settles.
const maxSettledPairs = 200

// ListDuplicateWorks pages the works that may be listed twice. Administrator only.
func (s *Server) ListDuplicateWorks(w http.ResponseWriter, r *http.Request, params gen.ListDuplicateWorksParams) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if s.workMerger == nil {
		writeJSON(w, s.logger, http.StatusOK, gen.DuplicateWorkPage{Items: []gen.DuplicateWorkPair{}})
		return
	}
	var after int64
	if params.After != nil {
		after = *params.After
	}
	limit := 50
	if params.Limit != nil {
		limit = min(max(*params.Limit, 1), maxSettledPairs)
	}
	page, err := s.workMerger.Duplicates(r.Context(), params.MediaType, after, limit)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, page)
}

// ResolveDuplicateWorks merges suggested pairs or keeps them apart. Administrator only.
func (s *Server) ResolveDuplicateWorks(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if s.workMerger == nil {
		s.unavailable(w, "merging is not available")
		return
	}
	var body gen.ResolveDuplicateWorksJSONRequestBody
	if !s.decodeBody(w, r, maxPairsBody, &body, "expected an action and the pairs it is for") {
		return
	}
	if !body.Action.Valid() || len(body.Pairs) == 0 || len(body.Pairs) > maxSettledPairs {
		writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "Invalid request", "expected merge or separate and up to 200 pairs")
		return
	}
	pairs := make([]WorkPair, len(body.Pairs))
	for at, pair := range body.Pairs {
		pairs[at] = WorkPair{WorkID: pair.WorkId, IntoWorkID: pair.IntoWorkId}
	}
	done, failed, err := s.workMerger.Settle(r.Context(), pairs, body.Action == gen.ResolveDuplicateWorksJSONBodyActionSeparate)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	s.logger.InfoContext(r.Context(), "duplicate works settled", "action", body.Action, "done", done, "failed", failed)
	writeJSON(w, s.logger, http.StatusOK, map[string]int64{"done": done, "failed": failed})
}

const maxPairsBody = 64 << 10

// ErrMergeRefused is a merge the two works cannot take.
var ErrMergeRefused = errors.New("apiserver: a work merges only into another work of its type")

func (s *Server) routeWorkID(w http.ResponseWriter, r *http.Request, handle func(http.ResponseWriter, *http.Request, int64)) {
	id, err := parsePathID(w, s, r, "id", "a work id must be a number")
	if err != nil {
		return
	}
	handle(w, r, id)
}

// GetWorkMergeSuggestion answers the work this one was found to be. Administrator only.
func (s *Server) GetWorkMergeSuggestion(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if s.workMerger == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	suggestion, found, err := s.workMerger.Suggestion(r.Context(), id)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	if !found {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, suggestion)
}

// MergeWork folds a work into another of its type, or previews it. Administrator only.
func (s *Server) MergeWork(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if s.workMerger == nil {
		s.unavailable(w, "merging is not available")
		return
	}
	var body gen.MergeWorkJSONRequestBody
	if !s.decodeBody(w, r, maxUserBody, &body, "expected the work to merge into") {
		return
	}
	preview := body.Preview != nil && *body.Preview
	merged, err := s.workMerger.Merge(r.Context(), id, body.Into, preview)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		s.notFound(w, "no such work")
	case errors.Is(err, ErrMergeRefused):
		writeProblem(w, s.logger, http.StatusConflict, TypeConflict, "Cannot merge", err.Error())
	case err != nil:
		writeError(w, s.logger, err)
	default:
		if !preview {
			s.logger.InfoContext(r.Context(), "work merged", "work_id", id, "into", body.Into, "files", merged.Files)
		}
		writeJSON(w, s.logger, http.StatusOK, merged)
	}
}

// ListWorkMerges lists the merges into a work that can be undone. Administrator only.
func (s *Server) ListWorkMerges(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if s.workMerger == nil {
		writeJSON(w, s.logger, http.StatusOK, []gen.WorkMergeEntry{})
		return
	}
	merges, err := s.workMerger.Absorbed(r.Context(), id)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, merges)
}

// UndoWorkMerge puts a merged-away work back. Administrator only.
func (s *Server) UndoWorkMerge(w http.ResponseWriter, r *http.Request, id, mergeID int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if s.workMerger == nil {
		s.unavailable(w, "merging is not available")
		return
	}
	err := s.workMerger.Undo(r.Context(), id, mergeID)
	switch {
	case errors.Is(err, ErrMergeRefused):
		writeProblem(w, s.logger, http.StatusConflict, TypeConflict, "Cannot undo", err.Error())
	case err != nil:
		writeError(w, s.logger, err)
	default:
		s.logger.InfoContext(r.Context(), "work merge undone", "work_id", id, "merge_id", mergeID)
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Server) routeUndoWorkMerge(w http.ResponseWriter, r *http.Request) {
	mergeID, err := parsePathID(w, s, r, "merge_id", "a merge id must be a number")
	if err != nil {
		return
	}
	s.routeWorkID(w, r, func(w http.ResponseWriter, r *http.Request, id int64) { s.UndoWorkMerge(w, r, id, mergeID) })
}
