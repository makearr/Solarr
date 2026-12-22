package apiserver_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/makearr/Solarr/internal/api/apiserver"
)

type fakeTVProviders struct{}

func (fakeTVProviders) List() []apiserver.TVProviderInfo { return nil }

func (fakeTVProviders) Test(_ context.Context, id string) (apiserver.TVProviderResult, bool) {
	return apiserver.TVProviderResult{ID: id, OK: true, Message: "Answered."}, id == "tvmaze"
}

func TestTestTVProvider_AsksOneProviderAsAnAdministrator(t *testing.T) {
	fixture := newAuthFixture(t, apiserver.AuthLocal)
	cookies := map[string][]*http.Cookie{}
	for _, name := range []string{"avs", "housemate"} {
		cookies[name] = fixture.login(t, name, testPassword).Result().Cookies()
	}
	for _, step := range []struct {
		user, id string
		status   int
	}{{"avs", "tvmaze", http.StatusOK}, {"avs", "nothing", http.StatusNotFound}, {"housemate", "tvmaze", http.StatusForbidden}} {
		request := httptest.NewRequest(http.MethodPost, "/api/v1/metadata/tv/providers/"+step.id+"/test", nil)
		request.AddCookie(cookies[step.user][0])
		if got := fixture.do(t, request); got.Code != step.status {
			t.Errorf("%s asking %s: %d %s, want %d", step.user, step.id, got.Code, got.Body, step.status)
		}
	}
}
