package apiserver_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/db/settings"
)

type fakeReleaseFilters struct {
	held []gen.ReleaseFilter
	// of is the subject the last call named, "person 5".
	of string
}

func (f *fakeReleaseFilters) ListOfSubject(_ context.Context, subject string, id int64) ([]gen.ReleaseFilter, error) {
	if id == 404 {
		return nil, apiserver.ErrPersonNotFound
	}
	f.of = fmt.Sprintf("%s %d", subject, id)
	return f.held, nil
}

func (f *fakeReleaseFilters) ReplaceOfSubject(_ context.Context, subject string, id int64, filters []gen.ReleaseFilter) error {
	f.of, f.held = fmt.Sprintf("%s %d", subject, id), filters
	return nil
}

func (f *fakeReleaseFilters) List(context.Context, int64) ([]gen.ReleaseFilter, error) {
	return f.held, nil
}

func (f *fakeReleaseFilters) Replace(_ context.Context, _ int64, filters []gen.ReleaseFilter) error {
	f.held = filters
	return nil
}

func TestReleaseFilters_AdministratorsReplaceAndReadThemBack(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")

	recorder := fixture.do(authedPut(t, cookies, "/api/v1/works/5/release-filters", `[{"kind":"group_deny","value":"BAD"}]`))
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"group_deny"`) || len(fixture.releaseFilters.held) != 1 {
		t.Fatalf("PUT = %d %s, held %+v", recorder.Code, recorder.Body, fixture.releaseFilters.held)
	}
	if recorder = fixture.do(authedGet(t, cookies, "/api/v1/works/5/release-filters")); !strings.Contains(recorder.Body.String(), `"BAD"`) {
		t.Errorf("GET = %d %s, want the rule back", recorder.Code, recorder.Body)
	}
}

func TestReleaseFilters_ARegularUserIsRefused(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "listener", settings.RoleReadonly)
	cookies := fixture.signIn(t, "listener")

	recorder := fixture.do(authedPut(t, cookies, "/api/v1/works/5/release-filters", `[]`))
	if recorder.Code != http.StatusForbidden || fixture.releaseFilters.held != nil {
		t.Errorf("PUT = %d, held %+v; want 403 and nothing stored", recorder.Code, fixture.releaseFilters.held)
	}
}

func TestReleaseFilters_AreKeptOnAFollowedPersonOrOrganisation(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "admin", settings.RoleAdmin)
	fixture.createUser(t, "listener", settings.RoleReadonly)
	admin, listener := fixture.signIn(t, "admin"), fixture.signIn(t, "listener")

	for path, of := range map[string]string{"/api/v1/people/5/release-filters": "person 5", "/api/v1/organisations/7/release-filters": "organisation 7"} {
		recorder := fixture.do(authedPut(t, admin, path, `[{"kind":"group_deny","value":"BAD"}]`))
		if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"BAD"`) || fixture.releaseFilters.of != of {
			t.Errorf("PUT %s = %d %s, stored on %q", path, recorder.Code, recorder.Body, fixture.releaseFilters.of)
		}
		fixture.releaseFilters.held = nil
		if recorder = fixture.do(authedPut(t, listener, path, `[{"kind":"group_deny","value":"BAD"}]`)); recorder.Code != http.StatusForbidden || fixture.releaseFilters.held != nil {
			t.Errorf("PUT %s by a regular user = %d, held %+v; want 403", path, recorder.Code, fixture.releaseFilters.held)
		}
		if recorder = fixture.do(authedGet(t, listener, path)); recorder.Code != http.StatusForbidden {
			t.Errorf("GET %s by a regular user = %d, want 403", path, recorder.Code)
		}
	}
	if recorder := fixture.do(authedGet(t, admin, "/api/v1/people/404/release-filters")); recorder.Code != http.StatusNotFound {
		t.Errorf("unknown person = %d, want 404", recorder.Code)
	}
}
