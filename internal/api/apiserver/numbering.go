package apiserver

import (
	"context"
	"errors"
	"net/http"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
)

// WorkNumbering numbers a work by another of its sources' lists (a series by TheTVDB's DVD order).
type WorkNumbering interface {
	// Choices answers the lists and the current one; ErrNoNumbering when the work has no other.
	Choices(ctx context.Context, workID int64) (choices []MediaChoice, current string, err error)
	// Renumber previews or applies numbering by basis, with the renames that go with it; ErrInvalidChoice for a basis
	// the work lacks.
	Renumber(ctx context.Context, workID int64, request RenumberRequest) (Renumbered, error)
}

// RenumberRequest is one preview or change of a work's order.
type RenumberRequest struct {
	Basis string
	// Preview changes nothing; KeepFiles changes the order and leaves the files' names.
	Preview, KeepFiles bool
}

// Renumbered is what moved, and the renames previewed or started with it.
type Renumbered struct {
	Plan    gen.NumberingPlan
	Renames []RootRename
	// RenameOff says a library of the work never renames files.
	RenameOff bool
}

// ErrNoNumbering is a work whose type, or whose sources, offer no other numbering.
var ErrNoNumbering = errors.New("apiserver: the work has no other numbering")

// GetWorkNumbering answers the lists a work can be numbered by.
func (s *Server) GetWorkNumbering(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if s.workNumbering == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	choices, current, err := s.workNumbering.Choices(r.Context(), id)
	if errors.Is(err, ErrNoNumbering) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	type choice struct {
		Key   string `json:"key"`
		Label string `json:"label"`
	}
	views := make([]choice, len(choices))
	for i, one := range choices {
		views[i] = choice(one)
	}
	writeJSON(w, s.logger, http.StatusOK, struct {
		Current string   `json:"current"`
		Choices []choice `json:"choices"`
	}{current, views})
}

// SetWorkNumbering previews or applies another numbering. Administrator only.
func (s *Server) SetWorkNumbering(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if s.workNumbering == nil {
		s.unavailable(w, "renumbering is not available")
		return
	}
	var body gen.SetWorkNumberingJSONRequestBody
	if !s.decodeBody(w, r, maxUserBody, &body, "expected a basis") {
		return
	}
	if body.Basis == "" {
		s.badRequest(w, "expected a basis")
		return
	}
	preview := body.Preview != nil && *body.Preview
	keep := body.KeepFiles != nil && *body.KeepFiles
	done, err := s.workNumbering.Renumber(r.Context(), id, RenumberRequest{Basis: body.Basis, Preview: preview, KeepFiles: keep})
	if errors.Is(err, ErrNoNumbering) {
		s.notFound(w, err.Error())
		return
	}
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	if !preview {
		s.logger.InfoContext(r.Context(), "work renumbered", "work_id", id, "basis", body.Basis, "moved", len(done.Plan.Moves))
	}
	plan := done.Plan
	plan.Renames = gen.LibraryRenamePlan{Roots: make([]gen.RootRenamePlan, len(done.Renames))}
	for i, rename := range done.Renames {
		plan.Renames.Roots[i] = gen.RootRenamePlan{RootFolderId: rename.RootFolderID, Plan: s.drainPlanView(r.Context(), rename.Plan)}
	}
	plan.RenameOff = done.RenameOff
	writeJSON(w, s.logger, http.StatusOK, plan)
}
