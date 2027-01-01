package apiserver

import (
	"context"
	"net/http"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
)

// WorkNarrators holds an audiobook's wanted narrators.
type WorkNarrators interface {
	// Narrators answers ErrSeriesNotFound for a work that is no audiobook.
	Narrators(ctx context.Context, workID int64) (gen.WorkNarrators, error)
	SetPreferred(ctx context.Context, workID int64, preferred []string) error
}

// GetWorkNarrators answers an audiobook's narrators. Administrator only.
func (s *Server) GetWorkNarrators(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if s.workNarrators == nil {
		s.unavailable(w, "narrators are not available")
		return
	}
	narrators, err := s.workNarrators.Narrators(r.Context(), id)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, narrators)
}

// SetWorkNarrators says which narrators an audiobook is wanted by. Administrator only.
func (s *Server) SetWorkNarrators(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if s.workNarrators == nil {
		s.unavailable(w, "narrators are not available")
		return
	}
	var body gen.SetWorkNarratorsJSONRequestBody
	if !s.decodeBody(w, r, maxImportBody, &body, "expected a list of narrators") {
		return
	}
	if err := s.workNarrators.SetPreferred(r.Context(), id, body.Preferred); err != nil {
		writeError(w, s.logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
