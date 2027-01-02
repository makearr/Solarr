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
	// Duplicates pages the pairs the filter admits that may be one work, strongest first; ErrBadCursor for a foreign after.
	Duplicates(ctx context.Context, filter PairFilter, after string, limit int) (gen.DuplicateWorkPage, error)
	// Settle merges each pair, or with separate remembers each as two works; a pair it cannot take is counted as failed.
	Settle(ctx context.Context, pairs []WorkPair, separate bool) (done, failed int64, err error)
}

// PairFilter narrows the suggested pairs to one media type and, when set, one library and one reason.
type PairFilter struct {
	MediaType  string
	CategoryID int64
	Reason     string
}

// ErrBadCursor is an after that no page answered.
var ErrBadCursor = errors.New("apiserver: after is not a page's next_after")

// previewedPairs is how many pairs a preview of a filter shows.
const previewedPairs = 20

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
	filter := PairFilter{MediaType: params.MediaType}
	if params.CategoryId != nil {
		filter.CategoryID = *params.CategoryId
	}
	if params.Reason != nil {
		filter.Reason = *params.Reason
	}
	var after string
	if params.After != nil {
		after = *params.After
	}
	limit := 50
	if params.Limit != nil {
		limit = min(max(*params.Limit, 1), maxSettledPairs)
	}
	page, err := s.workMerger.Duplicates(r.Context(), filter, after, limit)
	switch {
	case errors.Is(err, ErrBadCursor):
		writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "Invalid request", err.Error())
	case err != nil:
		writeError(w, s.logger, err)
	default:
		writeJSON(w, s.logger, http.StatusOK, page)
	}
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
	var named []gen.DuplicateWorkPair
	var pairs []WorkPair
	if body.Pairs != nil {
		for _, pair := range *body.Pairs {
			pairs = append(pairs, WorkPair{WorkID: pair.WorkId, IntoWorkID: pair.IntoWorkId})
		}
	}
	if !body.Action.Valid() || (body.Filter == nil) == (len(pairs) == 0) || len(pairs) > maxSettledPairs {
		writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "Invalid request", "expected merge or separate and either up to 200 pairs or a filter")
		return
	}
	preview := body.Preview != nil && *body.Preview
	answer := gen.DuplicateSettlement{Sample: []gen.DuplicateWorkPair{}}
	var filter PairFilter
	if body.Filter != nil {
		filter.MediaType = body.Filter.MediaType
		if body.Filter.CategoryId != nil {
			filter.CategoryID = *body.Filter.CategoryId
		}
		if body.Filter.Reason != nil {
			filter.Reason = *body.Filter.Reason
		}
		size := maxSettledPairs
		if preview {
			size = previewedPairs
		}
		page, err := s.workMerger.Duplicates(r.Context(), filter, "", size)
		if err != nil {
			writeError(w, s.logger, err)
			return
		}
		named, answer.Remaining = page.Items, page.Total
		for _, pair := range named {
			pairs = append(pairs, WorkPair{WorkID: pair.WorkId, IntoWorkID: pair.IntoWorkId})
		}
	}
	if preview {
		answer.Sample = append(answer.Sample, named...)
		writeJSON(w, s.logger, http.StatusOK, answer)
		return
	}
	var err error
	answer.Done, answer.Failed, err = s.workMerger.Settle(r.Context(), pairs, body.Action == gen.ResolveDuplicateWorksJSONBodyActionSeparate)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	answer.Remaining = max(answer.Remaining-answer.Done, 0)
	s.logger.InfoContext(r.Context(), "duplicate works settled", "action", body.Action, "done", answer.Done, "failed", answer.Failed)
	writeJSON(w, s.logger, http.StatusOK, answer)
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
