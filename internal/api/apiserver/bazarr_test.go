package apiserver_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/secrets"
)

type fakeBazarr struct{}

func (fakeBazarr) Read(_ context.Context, _, apiKey string) (apiserver.BazarrSettings, error) {
	if apiKey == "down" {
		return apiserver.BazarrSettings{}, fmt.Errorf("refused")
	}
	return apiserver.BazarrSettings{
		Profiles: []apiserver.BazarrProfile{
			{ID: 4, Name: "Both", Languages: []apiserver.BazarrLanguage{{Language: "en"}, {Language: "de", Forced: true, HearingImpaired: true}}},
			{ID: 5, Name: "Deaf", Languages: []apiserver.BazarrLanguage{{Language: "fr", HearingImpaired: true}}},
		},
		Providers: []apiserver.BazarrProvider{{Key: "subdl", APIKey: "dl-key"}, {Key: "opensubtitles"}, {Key: "unknown"}},
	}, nil
}

func TestBazarr_ReadShowsProfilesAndKnownProvidersAndNeedsAnAdministrator(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "admin", settings.RoleAdmin)
	fixture.createUser(t, "listener", settings.RoleReadonly)
	admin, reader := fixture.signIn(t, "admin"), fixture.signIn(t, "listener")
	const target = "/api/v1/settings/subtitles/bazarr/read"
	if recorder := fixture.do(postJSON(t, reader, target, `{"base_url":"http://bazarr.invalid:6767","api_key":"k"}`)); recorder.Code != http.StatusForbidden {
		t.Errorf("reader: status = %d, want 403", recorder.Code)
	}
	if recorder := fixture.do(postJSON(t, admin, target, `{"base_url":"ftp://x","api_key":"k"}`)); recorder.Code != http.StatusBadRequest {
		t.Errorf("bad address: status = %d, want 400", recorder.Code)
	}
	if recorder := fixture.do(postJSON(t, admin, target, `{"base_url":"http://bazarr.invalid:6767","api_key":"down"}`)); recorder.Code != http.StatusBadGateway {
		t.Errorf("unreachable: status = %d, want 502", recorder.Code)
	}
	recorder := fixture.do(postJSON(t, admin, target, `{"base_url":"http://bazarr.invalid:6767","api_key":"k"}`))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", recorder.Code, recorder.Body)
	}
	var body struct {
		Profiles  []struct{ Name string }
		Providers []struct {
			Key       string
			HasAPIKey bool `json:"has_api_key"`
		}
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Profiles) != 2 || len(body.Providers) != 2 || body.Providers[0].Key != "subdl" || !body.Providers[0].HasAPIKey || body.Providers[1].HasAPIKey {
		t.Errorf("body = %s", recorder.Body)
	}
}

func TestBazarr_ApplyBuildsALibraryProfileAndSwitchesProvidersOn(t *testing.T) {
	fixture := newWorksFixture(t)
	films, _ := fixture.createCategoryWithRoot(t, "Films", "/media/films")
	cipher, err := secrets.New(testArrCipherKey())
	if err != nil {
		t.Fatal(err)
	}
	fixture.cache.EnableSecrets(cipher)
	fixture.createUser(t, "admin", settings.RoleAdmin)
	admin := fixture.signIn(t, "admin")
	apply := func(body string) int {
		return fixture.do(postJSON(t, admin, "/api/v1/settings/subtitles/bazarr/apply", body)).Code
	}
	if code := apply(fmt.Sprintf(`{"base_url":"http://bazarr.invalid","api_key":"k","libraries":[{"profile_id":99,"category_id":%d}],"providers":[]}`, films.ID)); code != http.StatusBadRequest {
		t.Errorf("unknown profile: status = %d, want 400", code)
	}
	recorder := fixture.do(postJSON(t, admin, "/api/v1/settings/subtitles/bazarr/apply",
		fmt.Sprintf(`{"base_url":"http://bazarr.invalid","api_key":"k","libraries":[{"profile_id":4,"category_id":%d}],"providers":["subdl","opensubtitles"]}`, films.ID)))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", recorder.Code, recorder.Body)
	}
	var applied struct {
		Libraries, Providers int
		NeedsCredentials     []string `json:"needs_credentials"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &applied); err != nil {
		t.Fatal(err)
	}
	if applied.Libraries != 1 || applied.Providers != 2 || !slices.Equal(applied.NeedsCredentials, []string{"opensubtitles"}) {
		t.Errorf("applied = %s", recorder.Body)
	}
	profiles, err := fixture.cache.SubtitleProfiles(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var got settings.SubtitleProfile
	for _, profile := range profiles {
		if profile.CategoryID == films.ID {
			got = profile
		}
	}
	want := settings.SubtitleProfile{CategoryID: films.ID, Enabled: true, Languages: []string{"en", "de"}, Forced: "also", HearingImpaired: "any", MinScore: settings.DefaultSubtitleMinScore}
	if !slices.Equal(got.Languages, want.Languages) || got.Forced != want.Forced || got.HearingImpaired != want.HearingImpaired || !got.Enabled || got.MinScore != want.MinScore {
		t.Errorf("profile = %+v, want %+v", got, want)
	}
	states, _ := fixture.cache.SubtitleProviderStates(t.Context())
	for _, state := range states {
		if state.Provider == "subdl" && (!state.Enabled || !state.HasCredentials) {
			t.Errorf("subdl = %+v, want on with the key", state)
		}
	}
}
