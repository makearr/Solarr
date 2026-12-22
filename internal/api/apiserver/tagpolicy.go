package apiserver

import (
	"context"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
)

// TagPolicies holds what tags do to the items carrying them.
type TagPolicies interface {
	// Get answers a tag's policy; ErrTagNotFound for an unknown tag.
	Get(ctx context.Context, tagID int64) (gen.TagPolicy, error)
	// Set makes policy the tag's whole policy; ErrTagNotFound, or ErrInvalidChoice for something it names that is not there.
	Set(ctx context.Context, tagID int64, policy gen.TagPolicy) error
	// Effects answers what an item's tags do to it; ErrWorkUnknown for an unknown item.
	Effects(ctx context.Context, workID int64) (gen.TagEffects, error)
}

func (s *Server) mountTagPolicies(router chi.Router) {
	router.Get("/tags/{id}/policy", func(w http.ResponseWriter, r *http.Request) { s.routeWorkID(w, r, s.GetTagPolicy) })
	router.Get("/works/{id}/tag-effects", func(w http.ResponseWriter, r *http.Request) { s.routeWorkID(w, r, s.GetWorkTagEffects) })
	router.Put("/tags/{id}/policy", func(w http.ResponseWriter, r *http.Request) { s.routeWorkID(w, r, s.SetTagPolicy) })
}

// GetTagPolicy answers what a tag does. Administrator only.
func (s *Server) GetTagPolicy(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if s.tagPolicies == nil {
		writeProblem(w, s.logger, http.StatusServiceUnavailable, TypeUnavailable, "Unavailable", "tag policies are not available")
		return
	}
	s.writeTagPolicy(w, r, id)
}

// SetTagPolicy replaces what a tag does. Administrator only.
func (s *Server) SetTagPolicy(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if s.tagPolicies == nil {
		writeProblem(w, s.logger, http.StatusServiceUnavailable, TypeUnavailable, "Unavailable", "tag policies are not available")
		return
	}
	var body gen.TagPolicy
	if !s.decodeBody(w, r, maxSetupBody, &body, "expected a tag policy") {
		return
	}
	if err := s.tagPolicies.Set(r.Context(), id, body); err != nil {
		s.writeFollowError(w, err)
		return
	}
	s.writeTagPolicy(w, r, id)
}

func (s *Server) writeTagPolicy(w http.ResponseWriter, r *http.Request, id int64) {
	policy, err := s.tagPolicies.Get(r.Context(), id)
	if err != nil {
		s.writeFollowError(w, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, policy)
}

// GetWorkTagEffects answers what an item's tags do to it. Administrator only.
func (s *Server) GetWorkTagEffects(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if s.tagPolicies == nil {
		writeProblem(w, s.logger, http.StatusServiceUnavailable, TypeUnavailable, "Unavailable", "tag policies are not available")
		return
	}
	effects, err := s.tagPolicies.Effects(r.Context(), id)
	if err != nil {
		s.writeFollowError(w, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, effects)
}
