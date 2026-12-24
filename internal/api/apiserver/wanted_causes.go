package apiserver

import (
	"context"
	"net/http"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/api/authz"
	"github.com/makearr/Solarr/internal/db/settings"
)

// WantedCauseCounter is the part of the works list that counts why its wanted works are missing.
type WantedCauseCounter interface {
	WantedCauses(ctx context.Context, filter WorksFilter) ([]WantedCauseRow, error)
}

// WantedCauseRow is how many wanted works are missing for one reason; Refusal splits the refused ones by rule.
type WantedCauseRow struct {
	Cause, Refusal string
	Works          int64
}

// ListWantedCauses counts over the works the caller's Wanted list holds.
func (s *Server) ListWantedCauses(w http.ResponseWriter, r *http.Request, params gen.ListWantedCausesParams) {
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	counter, ok := s.works.(WantedCauseCounter)
	if !ok {
		s.unavailable(w, "the library is not available")
		return
	}
	rootFolderIDs, categoryIDs, err := s.sectionVisibility(access, params.CategoryId, false, nil, settings.PermissionRead)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	if params.CategoryId == nil {
		categoryIDs = s.workGrainedCategories(access, categoryIDs)
		rootFolderIDs = s.rootsOf(categoryIDs)
	}
	rows, err := counter.WantedCauses(r.Context(), WorksFilter{
		RootFolderIDs: rootFolderIDs, CategoryIDs: categoryIDs, Wanted: true, ExcludedTagIDs: blockedTagIDs(access),
		MediaTypes: s.libraryMediaTypes(params.CategoryId, false), ViewerAge: viewerAgeOf(access),
	})
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	body := gen.WantedCauses{}
	for _, row := range rows {
		cause := struct {
			Cause   gen.WantedCausesItemsCause `json:"cause"`
			Refusal *string                    `json:"refusal,omitempty"`
			Works   int64                      `json:"works"`
		}{Cause: gen.WantedCausesItemsCause(row.Cause), Refusal: strPtr(row.Refusal), Works: row.Works}
		body.Items = append(body.Items, cause)
	}
	writeJSON(w, s.logger, http.StatusOK, body)
}
