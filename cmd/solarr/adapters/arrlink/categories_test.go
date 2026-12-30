package arrlink

import (
	"maps"
	"testing"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/importing/arrimport"
	"github.com/makearr/Solarr/internal/platform/secrets"
)

// The categories a connected *Arr imports from are read; one that cannot be read is an error, not an empty answer.
func TestTakenCategories(t *testing.T) {
	cache := newSetupCache(t)
	cipher, err := secrets.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	cache.EnableSecrets(cipher)
	for _, app := range []settings.ArrApp{settings.ArrAppLidarr, settings.ArrAppProwlarr} {
		if _, err := cache.CreateArrInstance(t.Context(), settings.ArrInstanceRequest{
			App: app, Name: string(app), BaseURL: "http://" + string(app) + ".local", Enabled: true,
		}, secrets.Secret("k"), 1); err != nil {
			t.Fatal(err)
		}
	}
	served := `[{"name":"SAB","implementation":"Sabnzbd","fields":[{"name":"musicCategory","value":"Music-Lidarr"}]}]`
	got, err := TakenCategories(t.Context(), cache, func(string, string) arrimport.LidarrClient { return lidarrServing(served) })
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]bool{"music-lidarr": true}; !maps.Equal(got, want) {
		t.Errorf("taken = %v, want %v", got, want)
	}
	broken := func(string, string) arrimport.LidarrClient { return lidarrServing("not json") }
	if _, err := TakenCategories(t.Context(), cache, broken); err == nil {
		t.Error("an *Arr that cannot be read gave no error")
	}
}
