package apiserver_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/settings"
)

type memoryDismissals struct{ ids []string }

func (m *memoryDismissals) Dismissed(context.Context) ([]string, error) {
	return slices.Clone(m.ids), nil
}

func (m *memoryDismissals) Dismiss(_ context.Context, id string) error {
	m.ids = append(m.ids, id)
	return nil
}

func (m *memoryDismissals) Restore(_ context.Context, ids ...string) error {
	m.ids = slices.DeleteFunc(m.ids, func(id string) bool { return slices.Contains(ids, id) })
	return nil
}

type standingChecks struct{ checks []apiserver.HealthCheck }

func (s *standingChecks) Checks(context.Context) []apiserver.HealthCheck { return s.checks }

func TestHealthDismissal_HidesAPauseWarningUntilItComesAgain(t *testing.T) {
	pause := apiserver.HealthCheck{ID: "paused_tasks", Severity: apiserver.HealthWarning, Message: "Held.", Dismissible: true}
	source := &standingChecks{checks: []apiserver.HealthCheck{pause, {ID: "fault", Severity: apiserver.HealthWarning, Message: "Broken."}}}
	dismissals := &memoryDismissals{}
	fixture := newWorksFixtureWithLibrarySizeNavigationArtistsAndConfigPath(t, nil, nil, nil, nil, "", func(config *apiserver.Config) {
		config.SystemHealth, config.HealthDismissals = source, dismissals
	})
	fixture.createUser(t, "admin", settings.RoleAdmin)
	fixture.createUser(t, "viewer", settings.RoleUser)
	cookies := fixture.signIn(t, "admin")
	dismiss := func(who []*http.Cookie, method, id string) int {
		return fixture.do(authedRequest(t, who, method, "/api/v1/system/health/"+id+"/dismissal")).Code
	}
	dismissed := func() map[string]bool {
		var checks []struct {
			ID        string `json:"id"`
			Dismissed bool   `json:"dismissed"`
		}
		recorder := fixture.do(authedGet(t, cookies, "/api/v1/system/health"))
		if err := json.Unmarshal(recorder.Body.Bytes(), &checks); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		out := map[string]bool{}
		for _, check := range checks {
			out[check.ID] = check.Dismissed
		}
		return out
	}

	if code := dismiss(fixture.signIn(t, "viewer"), http.MethodPut, "paused_tasks"); code != http.StatusForbidden {
		t.Errorf("a user's dismissal = %d, want 403", code)
	}
	if code := dismiss(cookies, http.MethodPut, "fault"); code != http.StatusNotFound {
		t.Errorf("dismissing a fault = %d, want 404", code)
	}
	if code := dismiss(cookies, http.MethodPut, "paused_tasks"); code != http.StatusNoContent || !dismissed()["paused_tasks"] {
		t.Errorf("dismissal = %d, dismissed %v", code, dismissed())
	}
	if code := dismiss(cookies, http.MethodDelete, "paused_tasks"); code != http.StatusNoContent || dismissed()["paused_tasks"] {
		t.Errorf("restore = %d, dismissed %v", code, dismissed())
	}
	dismiss(cookies, http.MethodPut, "paused_tasks")
	source.checks = nil
	dismissed()
	source.checks = []apiserver.HealthCheck{pause}
	if dismissed()["paused_tasks"] {
		t.Error("a pause that ended and came again is still dismissed")
	}
}
