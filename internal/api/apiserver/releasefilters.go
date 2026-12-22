package apiserver

import (
	"context"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
)

// WorkReleaseFilters holds a series' own rules for the releases offered for it.
type WorkReleaseFilters interface {
	// List answers a work's rules; ErrSeriesNotFound for a work that is not a series.
	List(ctx context.Context, workID int64) ([]gen.ReleaseFilter, error)
	// Replace makes the rules the work's whole set; ErrInvalidChoice names the first rule that cannot be kept.
	Replace(ctx context.Context, workID int64, filters []gen.ReleaseFilter) error
	// ListOfSubject answers the rules kept on a person, organisation or tag; ErrPersonNotFound, ErrOrganisationNotFound or ErrTagNotFound for an unknown one.
	ListOfSubject(ctx context.Context, subject string, id int64) ([]gen.ReleaseFilter, error)
	// ReplaceOfSubject makes the rules the whole set of a person, organisation or tag; errors as ListOfSubject and Replace.
	ReplaceOfSubject(ctx context.Context, subject string, id int64, filters []gen.ReleaseFilter) error
}

// GetWorkReleaseFilters answers a series' rules. Administrator only.
func (s *Server) GetWorkReleaseFilters(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if s.workReleaseFilters == nil {
		writeProblem(w, s.logger, http.StatusServiceUnavailable, TypeUnavailable, "Unavailable", "release filters are not available")
		return
	}
	filters, err := s.workReleaseFilters.List(r.Context(), id)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, filters)
}

// SetWorkReleaseFilters replaces a series' rules. Administrator only.
func (s *Server) SetWorkReleaseFilters(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if s.workReleaseFilters == nil {
		writeProblem(w, s.logger, http.StatusServiceUnavailable, TypeUnavailable, "Unavailable", "release filters are not available")
		return
	}
	var body gen.SetWorkReleaseFiltersJSONRequestBody
	if !s.decodeBody(w, r, maxSetupBody, &body, "expected a list of rules") {
		return
	}
	if err := s.workReleaseFilters.Replace(r.Context(), id, body); err != nil {
		writeError(w, s.logger, err)
		return
	}
	filters, err := s.workReleaseFilters.List(r.Context(), id)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, filters)
}

func (s *Server) mountReleaseFilters(router chi.Router) {
	mount := func(base string, get, set func(http.ResponseWriter, *http.Request, int64)) {
		router.Get(base+"/{id}/release-filters", func(w http.ResponseWriter, r *http.Request) { s.routeWorkID(w, r, get) })
		router.Put(base+"/{id}/release-filters", func(w http.ResponseWriter, r *http.Request) { s.routeWorkID(w, r, set) })
	}
	mount("/people", s.GetPersonReleaseFilters, s.SetPersonReleaseFilters)
	mount("/organisations", s.GetOrganisationReleaseFilters, s.SetOrganisationReleaseFilters)
	mount("/tags", s.GetTagReleaseFilters, s.SetTagReleaseFilters)
}

// GetTagReleaseFilters answers the rules kept on a tag. Administrator only.
func (s *Server) GetTagReleaseFilters(w http.ResponseWriter, r *http.Request, id int64) {
	if s.requireAdministrator(w, r) {
		s.getSubjectFilters(w, r, SubjectTag, id)
	}
}

// SetTagReleaseFilters replaces them. Administrator only.
func (s *Server) SetTagReleaseFilters(w http.ResponseWriter, r *http.Request, id int64) {
	if s.requireAdministrator(w, r) {
		s.setSubjectFilters(w, r, SubjectTag, id)
	}
}

// GetPersonReleaseFilters answers the rules kept on a person. Administrator only.
func (s *Server) GetPersonReleaseFilters(w http.ResponseWriter, r *http.Request, id int64) {
	if s.requireAdministrator(w, r) {
		s.getSubjectFilters(w, r, SubjectPerson, id)
	}
}

// SetPersonReleaseFilters replaces them. Administrator only.
func (s *Server) SetPersonReleaseFilters(w http.ResponseWriter, r *http.Request, id int64) {
	if s.requireAdministrator(w, r) {
		s.setSubjectFilters(w, r, SubjectPerson, id)
	}
}

// GetOrganisationReleaseFilters answers the rules kept on an organisation. Administrator only.
func (s *Server) GetOrganisationReleaseFilters(w http.ResponseWriter, r *http.Request, id int64) {
	if s.requireAdministrator(w, r) {
		s.getSubjectFilters(w, r, SubjectOrganisation, id)
	}
}

// SetOrganisationReleaseFilters replaces them. Administrator only.
func (s *Server) SetOrganisationReleaseFilters(w http.ResponseWriter, r *http.Request, id int64) {
	if s.requireAdministrator(w, r) {
		s.setSubjectFilters(w, r, SubjectOrganisation, id)
	}
}

func (s *Server) getSubjectFilters(w http.ResponseWriter, r *http.Request, subject string, id int64) {
	if s.workReleaseFilters == nil {
		writeProblem(w, s.logger, http.StatusServiceUnavailable, TypeUnavailable, "Unavailable", "release filters are not available")
		return
	}
	filters, err := s.workReleaseFilters.ListOfSubject(r.Context(), subject, id)
	if err != nil {
		s.writeFollowError(w, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, filters)
}

func (s *Server) setSubjectFilters(w http.ResponseWriter, r *http.Request, subject string, id int64) {
	if s.workReleaseFilters == nil {
		writeProblem(w, s.logger, http.StatusServiceUnavailable, TypeUnavailable, "Unavailable", "release filters are not available")
		return
	}
	var body []gen.ReleaseFilter
	if !s.decodeBody(w, r, maxSetupBody, &body, "expected a list of rules") {
		return
	}
	if err := s.workReleaseFilters.ReplaceOfSubject(r.Context(), subject, id, body); err != nil {
		s.writeFollowError(w, err)
		return
	}
	s.getSubjectFilters(w, r, subject, id)
}
