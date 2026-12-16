package apiserver_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/db/settings"
)

func TestDiscoverSettings_AreAdministratorOnly(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "listener", settings.RoleReadonly)
	cookies := fixture.signIn(t, "listener")
	for _, request := range []*http.Request{
		authedGet(t, cookies, "/api/v1/settings/discover"),
		authedPut(t, cookies, "/api/v1/settings/discover", `{"enabled":true,"exclude_genres":[],"exclude_networks":[]}`),
		authedPut(t, cookies, "/api/v1/settings/discover/libraries/1", `{}`),
	} {
		if recorder := fixture.do(request); recorder.Code != http.StatusForbidden {
			t.Errorf("%s %s = %d, want 403", request.Method, request.URL.Path, recorder.Code)
		}
	}
}

func TestDiscoverSettings_SwitchLibraryAndGeneralShareOneState(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")
	movies, err := fixture.cache.CreateCategory(t.Context(), "movie", "Movies", 10)
	if err != nil {
		t.Fatal(err)
	}

	read := func() gen.DiscoverSettings {
		recorder := fixture.do(authedGet(t, cookies, "/api/v1/settings/discover"))
		if recorder.Code != http.StatusOK {
			t.Fatalf("get = %d, %s", recorder.Code, recorder.Body)
		}
		var body gen.DiscoverSettings
		if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return body
	}
	if before := read(); before.Global.Enabled || len(before.Libraries) != 1 || before.Libraries[0].Enabled || before.Libraries[0].TotalAmount != 60 || len(before.Libraries[0].Types) != 5 {
		t.Fatalf("defaults = %+v", before)
	}
	if recorder := fixture.do(authedPatch(t, cookies, "/api/v1/settings/general", `{"recommendations":true}`)); recorder.Code != http.StatusOK {
		t.Fatalf("patch general = %d, %s", recorder.Code, recorder.Body)
	}
	if !read().Global.Enabled {
		t.Error("the General switch did not reach Discover")
	}
	if recorder := fixture.do(authedPut(t, cookies, "/api/v1/settings/discover", `{"enabled":true,"exclude_genres":["Reality"],"exclude_networks":[],"classic_age_years":30,"min_rating":7.5,"min_votes":500,"auto_add_per_day":3,"auto_add_search":false}`)); recorder.Code != http.StatusOK {
		t.Fatalf("put = %d, %s", recorder.Code, recorder.Body)
	}

	body := read().Libraries[0]
	body.Enabled, body.TotalAmount, body.ExcludeGenres = true, 30, []string{"Talk"}
	body.Types[1].Enabled = false
	raw, _ := json.Marshal(body)
	path := "/api/v1/settings/discover/libraries/" + itoa(movies.ID)
	if recorder := fixture.do(authedPut(t, cookies, path, string(raw))); recorder.Code != http.StatusOK {
		t.Fatalf("put library = %d, %s", recorder.Code, recorder.Body)
	}
	after := read()
	if got := after.Global.ExcludeGenres; !reflect.DeepEqual(got, []string{"Reality"}) {
		t.Errorf("global genres = %v", got)
	}
	if got := after.Libraries[0]; !got.Enabled || got.TotalAmount != 30 || !reflect.DeepEqual(got.ExcludeGenres, []string{"Talk"}) || got.Types[1].Enabled {
		t.Errorf("library = %+v", got)
	}

	body.TotalAmount = 0
	raw, _ = json.Marshal(body)
	if recorder := fixture.do(authedPut(t, cookies, path, string(raw))); recorder.Code != http.StatusBadRequest {
		t.Errorf("a total of 0 = %d, want 400", recorder.Code)
	}
	if recorder := fixture.do(authedPut(t, cookies, "/api/v1/settings/discover/libraries/9999", string(raw))); recorder.Code != http.StatusNotFound {
		t.Errorf("unknown library = %d, want 404", recorder.Code)
	}
}

// fakeDiscoverRefresher records the refreshes asked for and fails them on request.
type fakeDiscoverRefresher struct {
	err   error
	asked []int64
}

func (f *fakeDiscoverRefresher) RefreshDiscover(_ context.Context, categoryID int64) error {
	f.asked = append(f.asked, categoryID)
	return f.err
}
func (f *fakeDiscoverRefresher) ForgetDiscover(context.Context, int64) error { return nil }
func (f *fakeDiscoverRefresher) MoreDiscover(context.Context, int64, string) (int, bool, error) {
	return 0, true, nil
}

// Saved settings with a refresh that could not be queued are not reported as a plain success.
func TestDiscoverSettings_ARefreshThatCannotBeQueuedIsNotASuccess(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")
	fixture.discoverRefresher.err = errors.New("queue unavailable")
	recorder := fixture.do(authedPut(t, cookies, "/api/v1/settings/discover", `{"enabled":true,"exclude_genres":[],"exclude_networks":[],"classic_age_years":30,"min_rating":7.5,"min_votes":500,"auto_add_per_day":3,"auto_add_search":false}`))
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("put = %d, %s; want 503", recorder.Code, recorder.Body)
	}
	if !fixture.cache.Snapshot().DiscoverGlobal().Enabled {
		t.Error("the settings were not kept although only the refresh failed")
	}
}

func TestGeneralSettings_FollowSweepBudgetIsSavedAndBounded(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")
	budget := func() int {
		recorder := fixture.do(authedGet(t, cookies, "/api/v1/settings/general"))
		var body gen.GeneralSettings
		if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil || body.FollowSweepBudget == nil {
			t.Fatalf("general = %d, %s (%v)", recorder.Code, recorder.Body, err)
		}
		return *body.FollowSweepBudget
	}
	if got := budget(); got != settings.DefaultFollowSweepBudget {
		t.Fatalf("default budget = %d", got)
	}
	if recorder := fixture.do(authedPatch(t, cookies, "/api/v1/settings/general", `{"follow_sweep_budget":0}`)); recorder.Code != http.StatusOK || budget() != 0 {
		t.Fatalf("patch 0 = %d, %s, budget %d", recorder.Code, recorder.Body, budget())
	}
	if recorder := fixture.do(authedPatch(t, cookies, "/api/v1/settings/general", `{"follow_sweep_budget":20000}`)); recorder.Code != http.StatusBadRequest || budget() != 0 {
		t.Fatalf("patch 20000 = %d, %s, budget %d, want 400 and unchanged", recorder.Code, recorder.Body, budget())
	}
}

func TestGeneralSettings_MediaServerTuningIsSavedAndBounded(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")
	read := func() (int, int) {
		recorder := fixture.do(authedGet(t, cookies, "/api/v1/settings/general"))
		var body gen.GeneralSettings
		if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil || body.MediaServerPushDebounceSeconds == nil || body.MediaServerPlayedPercent == nil {
			t.Fatalf("general = %d, %s (%v)", recorder.Code, recorder.Body, err)
		}
		return *body.MediaServerPushDebounceSeconds, *body.MediaServerPlayedPercent
	}
	if recorder := fixture.do(authedPatch(t, cookies, "/api/v1/settings/general", `{"media_server_push_debounce_seconds":30,"media_server_played_percent":80}`)); recorder.Code != http.StatusOK {
		t.Fatalf("patch = %d, %s", recorder.Code, recorder.Body)
	}
	if wait, percent := read(); wait != 30 || percent != 80 {
		t.Fatalf("saved = %d, %d, want 30, 80", wait, percent)
	}
	for _, bad := range []string{`{"media_server_played_percent":101}`, `{"media_server_push_debounce_seconds":99999}`} {
		if recorder := fixture.do(authedPatch(t, cookies, "/api/v1/settings/general", bad)); recorder.Code != http.StatusBadRequest {
			t.Fatalf("patch %s = %d, want 400", bad, recorder.Code)
		}
	}
	if wait, percent := read(); wait != 30 || percent != 80 {
		t.Fatalf("after refused = %d, %d, want unchanged", wait, percent)
	}
}
