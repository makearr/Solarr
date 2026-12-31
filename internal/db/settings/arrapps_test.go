package settings_test

import (
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/storetest"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/secrets"
	"github.com/makearr/Solarr/migrations"
)

// The schema lists the apps too: one the code accepts and the database refuses can never be connected.
func TestEveryArrAppCanBeStored(t *testing.T) {
	directory := t.TempDir()
	opened, err := storetest.Open(t, clock.NewFakeAtEpoch(), store.Config{
		Name: "settings", Path: filepath.Join(directory, "settings.db"), Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = opened.Close() })
	owner, err := migrations.Settings()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(t.Context(), opened, directory, owner); err != nil {
		t.Fatal(err)
	}
	cache, err := settings.NewCache(t.Context(), opened)
	if err != nil {
		t.Fatal(err)
	}
	cipher, err := secrets.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	cache.EnableSecrets(cipher)
	for _, app := range []settings.ArrApp{
		settings.ArrAppLidarr, settings.ArrAppSonarr, settings.ArrAppRadarr, settings.ArrAppReadarr, settings.ArrAppChaptarr,
		settings.ArrAppWhisparr, settings.ArrAppProwlarr, settings.ArrAppMylar, settings.ArrAppKapowarr, settings.ArrAppComicarr,
	} {
		request := settings.ArrInstanceRequest{App: app, Name: "one", BaseURL: "http://arr.local", Enabled: true}
		if _, err := cache.CreateArrInstance(t.Context(), request, secrets.Secret("k"), 1); err != nil {
			t.Errorf("%s: %v", app, err)
		}
	}
}
