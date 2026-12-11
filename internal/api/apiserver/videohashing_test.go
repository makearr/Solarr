package apiserver_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/db/settings"
)

func TestVideoHashing_IsOnUntilAnAdministratorTurnsItOff(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "admin", settings.RoleAdmin)
	fixture.createUser(t, "listener", settings.RoleReadonly)
	admin, listener := fixture.signIn(t, "admin"), fixture.signIn(t, "listener")

	if recorder := fixture.do(authedGet(t, admin, "/api/v1/settings/video-hashing")); !strings.Contains(recorder.Body.String(), `"enabled":true`) {
		t.Errorf("default: %s, want enabled", recorder.Body)
	}
	if recorder := fixture.do(authedGet(t, listener, "/api/v1/settings/video-hashing")); recorder.Code != http.StatusForbidden {
		t.Errorf("listener GET: status %d, want 403", recorder.Code)
	}
	put := func(cookies []*http.Cookie) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodPut, "/api/v1/settings/video-hashing", strings.NewReader(`{"enabled":false}`))
		request.Header.Set("Content-Type", "application/json")
		for _, cookie := range cookies {
			request.AddCookie(cookie)
		}
		return fixture.do(request)
	}
	if recorder := put(listener); recorder.Code != http.StatusForbidden {
		t.Errorf("listener PUT: status %d, want 403", recorder.Code)
	}
	if recorder := put(admin); recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"enabled":false`) {
		t.Errorf("admin PUT: status %d, body %s, want disabled", recorder.Code, recorder.Body)
	}
	if recorder := fixture.do(authedGet(t, admin, "/api/v1/settings/video-hashing")); !strings.Contains(recorder.Body.String(), `"enabled":false`) {
		t.Errorf("after PUT: %s, want disabled", recorder.Body)
	}
}

func TestImportDuplicates_CheckIsOnAndBlocklistOffUntilAnAdministratorChangesThem(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "admin", settings.RoleAdmin)
	fixture.createUser(t, "listener", settings.RoleReadonly)
	admin, listener := fixture.signIn(t, "admin"), fixture.signIn(t, "listener")

	if recorder := fixture.do(authedGet(t, admin, "/api/v1/settings/import-duplicates")); !strings.Contains(recorder.Body.String(), `"check":true`) ||
		!strings.Contains(recorder.Body.String(), `"blocklist":false`) {
		t.Errorf("default: %s, want the check on and the blocklist off", recorder.Body)
	}
	put := func(cookies []*http.Cookie) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodPut, "/api/v1/settings/import-duplicates", strings.NewReader(`{"check":true,"blocklist":true}`))
		request.Header.Set("Content-Type", "application/json")
		for _, cookie := range cookies {
			request.AddCookie(cookie)
		}
		return fixture.do(request)
	}
	if recorder := put(listener); recorder.Code != http.StatusForbidden {
		t.Errorf("listener PUT: status %d, want 403", recorder.Code)
	}
	if recorder := put(admin); recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"blocklist":true`) {
		t.Errorf("admin PUT: status %d, body %s, want the blocklist on", recorder.Code, recorder.Body)
	}
}

func TestVideoHashing_TuningIsStoredAndOutOfRangeIsRefusedWholly(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "admin", settings.RoleAdmin)
	admin := fixture.signIn(t, "admin")
	put := func(body string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodPut, "/api/v1/settings/video-hashing", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		for _, cookie := range admin {
			request.AddCookie(cookie)
		}
		return fixture.do(request)
	}
	if recorder := fixture.do(authedGet(t, admin, "/api/v1/settings/video-hashing")); !strings.Contains(recorder.Body.String(), `"parallel_files":2`) {
		t.Errorf("defaults: %s, want 2 files", recorder.Body)
	}
	if recorder := put(`{"enabled":false,"parallel_files":3}`); recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"parallel_files":3`) {
		t.Fatalf("PUT: %d %s", recorder.Code, recorder.Body)
	}
	for _, body := range []string{`{"enabled":false,"parallel_files":9}`, `{"enabled":false,"parallel_files":0}`} {
		if recorder := put(body); recorder.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", body, recorder.Code)
		}
	}
	if recorder := fixture.do(authedGet(t, admin, "/api/v1/settings/video-hashing")); !strings.Contains(recorder.Body.String(), `"parallel_files":3`) {
		t.Errorf("after refusals: %s, want 3 kept", recorder.Body)
	}
	if recorder := put(`{"enabled":true}`); recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"parallel_files":3`) {
		t.Errorf("a PUT without the tuning: %d %s, want it kept", recorder.Code, recorder.Body)
	}
}
