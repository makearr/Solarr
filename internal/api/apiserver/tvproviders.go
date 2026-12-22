package apiserver

import (
	"context"
	"net/http"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/api/authz"
)

// TVProviderInfo is one TV metadata provider as the Metadata settings page lists it.
type TVProviderInfo struct {
	ID, Name, Adds string
	// Key is "not_needed", "missing", "stored" or "built_in".
	Key string
}

// TVProviderResult is one provider's answer to the test question.
type TVProviderResult struct {
	ID      string
	OK      bool
	Message string
}

// TVProviders reports the TV metadata providers and tests them live.
type TVProviders interface {
	List() []TVProviderInfo
	// Test asks one provider; false means there is none by that id.
	Test(ctx context.Context, id string) (TVProviderResult, bool)
}

// ListTVProviders answers each provider and whether it has the key it needs, asking nothing of the providers.
func (s *Server) ListTVProviders(w http.ResponseWriter, r *http.Request) {
	if _, err := authz.FromContext(r.Context()); err != nil {
		writeError(w, s.logger, err)
		return
	}
	if s.tvProviders == nil {
		writeProblem(w, s.logger, http.StatusServiceUnavailable, TypeUnavailable, "Unavailable", "TV metadata is not wired")
		return
	}
	listed := s.tvProviders.List()
	view := make([]gen.TVProvider, 0, len(listed))
	for _, provider := range listed {
		view = append(view, gen.TVProvider{
			Id: gen.TVProviderId(provider.ID), Name: provider.Name, Adds: provider.Adds, Key: gen.TVProviderKey(provider.Key),
		})
	}
	writeJSON(w, s.logger, http.StatusOK, view)
}

// TestTVProvider asks one provider one cheap question. Administrator only.
func (s *Server) TestTVProvider(w http.ResponseWriter, r *http.Request, id string) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if s.tvProviders == nil {
		writeProblem(w, s.logger, http.StatusServiceUnavailable, TypeUnavailable, "Unavailable", "TV metadata is not wired")
		return
	}
	result, found := s.tvProviders.Test(r.Context(), id)
	if !found {
		writeProblem(w, s.logger, http.StatusNotFound, TypeNotFound, "Not found", "there is no such series provider")
		return
	}
	writeJSON(w, s.logger, http.StatusOK, gen.TVProviderTest{
		Id: gen.TVProviderTestId(result.ID), Ok: result.OK, Message: result.Message, TestedAt: s.auth.Clock.Now().UTC(),
	})
}
