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
	// SubjectTags answers the tags put on a person or organisation; ErrPersonNotFound or ErrOrganisationNotFound for an unknown one.
	SubjectTags(ctx context.Context, subject string, id int64) ([]string, error)
	// SetSubjectTags makes names their tags; errors as SubjectTags, and ErrInvalidChoice for a name that cannot be a tag.
	SetSubjectTags(ctx context.Context, subject string, id int64, names []string) error
}

func (s *Server) mountTagPolicies(router chi.Router) {
	router.Get("/tags/{id}/policy", func(w http.ResponseWriter, r *http.Request) { s.routeWorkID(w, r, s.GetTagPolicy) })
	router.Get("/works/{id}/tag-effects", func(w http.ResponseWriter, r *http.Request) { s.routeWorkID(w, r, s.GetWorkTagEffects) })
	mount := func(base string, get, set func(http.ResponseWriter, *http.Request, int64)) {
		router.Get(base+"/{id}/tags", func(w http.ResponseWriter, r *http.Request) { s.routeWorkID(w, r, get) })
		router.Put(base+"/{id}/tags", func(w http.ResponseWriter, r *http.Request) { s.routeWorkID(w, r, set) })
	}
	mount("/people", s.GetPersonTags, s.SetPersonTags)
	mount("/organisations", s.GetOrganisationTags, s.SetOrganisationTags)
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

// subjectTags reads, after writing when asked, the tags of a person or organisation.
func (s *Server) subjectTags(w http.ResponseWriter, r *http.Request, subject string, id int64, write bool) {
	if s.tagPolicies == nil {
		writeProblem(w, s.logger, http.StatusServiceUnavailable, TypeUnavailable, "Unavailable", "tag policies are not available")
		return
	}
	if write {
		var names []string
		if !s.decodeBody(w, r, maxSetupBody, &names, "expected a list of tag names") {
			return
		}
		if err := s.tagPolicies.SetSubjectTags(r.Context(), subject, id, names); err != nil {
			s.writeFollowError(w, err)
			return
		}
	}
	names, err := s.tagPolicies.SubjectTags(r.Context(), subject, id)
	if err != nil {
		s.writeFollowError(w, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, names)
}

// GetPersonTags answers the tags put on a person. Administrator only.
func (s *Server) GetPersonTags(w http.ResponseWriter, r *http.Request, id int64) {
	if s.requireAdministrator(w, r) {
		s.subjectTags(w, r, SubjectPerson, id, false)
	}
}

// SetPersonTags replaces them. Administrator only.
func (s *Server) SetPersonTags(w http.ResponseWriter, r *http.Request, id int64) {
	if s.requireAdministrator(w, r) {
		s.subjectTags(w, r, SubjectPerson, id, true)
	}
}

// GetOrganisationTags answers the tags put on an organisation. Administrator only.
func (s *Server) GetOrganisationTags(w http.ResponseWriter, r *http.Request, id int64) {
	if s.requireAdministrator(w, r) {
		s.subjectTags(w, r, SubjectOrganisation, id, false)
	}
}

// SetOrganisationTags replaces them. Administrator only.
func (s *Server) SetOrganisationTags(w http.ResponseWriter, r *http.Request, id int64) {
	if s.requireAdministrator(w, r) {
		s.subjectTags(w, r, SubjectOrganisation, id, true)
	}
}
