package settings_test

import (
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/secrets"
)

func TestSubtitleProfile_IsOffUntilSavedAndValidatedWhenSaved(t *testing.T) {
	cache, _ := newCache(t)
	category, err := cache.CreateCategory(t.Context(), "movie", "Films", 10)
	if err != nil {
		t.Fatal(err)
	}
	profiles, err := cache.SubtitleProfiles(t.Context())
	if err != nil || len(profiles) != 1 || profiles[0].Enabled || profiles[0].MinScore != settings.DefaultSubtitleMinScore {
		t.Fatalf("profiles = %+v, %v; want one library with the profile off", profiles, err)
	}
	saved := settings.SubtitleProfile{CategoryID: category.ID, Enabled: true, Languages: []string{"de", "en"}, Forced: "also", HearingImpaired: "ignore", MinScore: 70}
	if err := cache.SetSubtitleProfile(t.Context(), saved); err != nil {
		t.Fatal(err)
	}
	profiles, _ = cache.SubtitleProfiles(t.Context())
	if !reflect.DeepEqual(profiles[0], saved) {
		t.Errorf("profile = %+v, want %+v", profiles[0], saved)
	}
	for name, bad := range map[string]settings.SubtitleProfile{
		"a language twice":      {CategoryID: category.ID, Languages: []string{"en", "en"}, Forced: "ignore", HearingImpaired: "any", MinScore: 60},
		"a language not a code": {CategoryID: category.ID, Languages: []string{"english"}, Forced: "ignore", HearingImpaired: "any", MinScore: 60},
		"a forced rule unknown": {CategoryID: category.ID, Forced: "sometimes", HearingImpaired: "any", MinScore: 60},
		"a score past 100":      {CategoryID: category.ID, Forced: "ignore", HearingImpaired: "any", MinScore: 101},
	} {
		if err := cache.SetSubtitleProfile(t.Context(), bad); err == nil {
			t.Errorf("%s was saved", name)
		}
	}
}

func TestSubtitleProvider_CredentialsAreSealedKeptOnASwitchAndClearedByAnEmptyOne(t *testing.T) {
	cache, _ := cacheWithSecrets(t)
	account := secrets.Secret("key:user:pass")
	if err := cache.SetSubtitleProvider(t.Context(), settings.SubtitleOpenSubtitles, true, &account); err != nil {
		t.Fatal(err)
	}
	if err := cache.SetSubtitleProvider(t.Context(), settings.SubtitleOpenSubtitles, false, nil); err != nil {
		t.Fatal(err)
	}
	opened, err := cache.SubtitleCredentials(t.Context(), settings.SubtitleOpenSubtitles)
	if err != nil || opened != account {
		t.Errorf("credentials = %q, %v; want them kept across a switch", opened, err)
	}
	states, _ := cache.SubtitleProviderStates(t.Context())
	if states[0].Provider != settings.SubtitleOpenSubtitles || states[0].Enabled || !states[0].HasCredentials {
		t.Errorf("state = %+v", states[0])
	}
	empty := secrets.Secret("")
	if err := cache.SetSubtitleProvider(t.Context(), settings.SubtitleOpenSubtitles, true, &empty); err != nil {
		t.Fatal(err)
	}
	if opened, _ := cache.SubtitleCredentials(t.Context(), settings.SubtitleOpenSubtitles); opened != "" {
		t.Errorf("credentials = %q after clearing", opened)
	}
	if err := cache.SetSubtitleProvider(t.Context(), "nowhere", true, nil); err == nil {
		t.Error("an unknown provider was saved")
	}
}
