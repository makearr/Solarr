package settings_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/migrations"
)

func TestSetLibrarySettings_StoresATypedValueAndAnUnknownOrMistypedKeyChangesNothing(t *testing.T) {
	cache, _ := newCache(t)
	music := mustCategory(t, cache, "music", "Music", 10)
	other := mustCategory(t, cache, "music", "Other", 11)

	delay := settings.ProtocolDelayMinutesKey.Def().Key
	if err := cache.SetLibrarySettings(t.Context(), music.ID, map[string]json.RawMessage{delay: json.RawMessage("90")}); err != nil {
		t.Fatal(err)
	}
	snapshot := cache.Snapshot()
	if got := settings.GetLibrary(snapshot, music.ID, settings.ProtocolDelayMinutesKey); got != 90 {
		t.Errorf("music delay = %d, want 90", got)
	}
	if got := settings.GetLibrary(snapshot, other.ID, settings.ProtocolDelayMinutesKey); got != 0 {
		t.Errorf("another library's delay = %d, want its default 0", got)
	}

	for name, changes := range map[string]map[string]json.RawMessage{
		"unknown key":  {"no.such.key": json.RawMessage("1")},
		"wrong type":   {delay: json.RawMessage(`"soon"`)},
		"out of range": {delay: json.RawMessage("99999")},
		"not a choice": {settings.PreferredProtocolKey.Def().Key: json.RawMessage(`"gopher"`)},
	} {
		if err := cache.SetLibrarySettings(t.Context(), music.ID, changes); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if got := settings.GetLibrary(cache.Snapshot(), music.ID, settings.ProtocolDelayMinutesKey); got != 90 {
		t.Errorf("a refused change moved the delay to %d, want 90", got)
	}

	if err := cache.SetLibrarySettings(t.Context(), music.ID, map[string]json.RawMessage{delay: json.RawMessage("0")}); err != nil {
		t.Fatal(err)
	}
	if saved := cache.Snapshot().LibrarySettingValues(music.ID); len(saved) != 0 {
		t.Errorf("a value back at its default keeps rows %v, want none", saved)
	}
}

// A database of the last release has the delay profile on the category row; the migration carries it over.
func TestMigration_CarriesTheDelayProfileOfTheLastReleaseIntoLibrarySettings(t *testing.T) {
	directory := t.TempDir()
	backups := filepath.Join(directory, "backups")
	if err := os.MkdirAll(backups, 0o755); err != nil {
		t.Fatal(err)
	}
	fake := clock.NewFakeAtEpoch()
	opened, err := store.Open(t.Context(), fake, store.Config{Name: "settings", Path: filepath.Join(directory, "settings.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = opened.Close() })
	full, err := migrations.Settings()
	if err != nil {
		t.Fatal(err)
	}
	release := full
	release.Migrations = nil
	for _, migration := range full.Migrations {
		if migration.Version <= 79 {
			release.Migrations = append(release.Migrations, migration)
		}
	}
	if err := store.Migrate(t.Context(), opened, backups, release); err != nil {
		t.Fatalf("release schema: %v", err)
	}
	if err := opened.Write(t.Context(), store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		for _, statement := range []string{
			`INSERT INTO category (media_type, name, priority_rank, kind, preferred_protocol, protocol_delay_minutes, quality_upgrades) VALUES ('music', 'Delayed', 10, 'music', 'torrent', 45, 0)`,
			`INSERT INTO category (media_type, name, priority_rank, kind) VALUES ('music', 'Plain', 11, 'music')`,
		} {
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(t.Context(), opened, backups, full); err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	cache, err := settings.NewCache(t.Context(), opened)
	if err != nil {
		t.Fatal(err)
	}
	var delayed, plain settings.Category
	for _, category := range cache.Snapshot().Categories() {
		switch category.Name {
		case "Delayed":
			delayed = category
		case "Plain":
			plain = category
		}
	}
	if delayed.PreferredProtocol != "torrent" || delayed.ProtocolDelayMinutes != 45 {
		t.Errorf("upgraded library = %q after %d minutes, want torrent after 45", delayed.PreferredProtocol, delayed.ProtocolDelayMinutes)
	}
	if delayed.QualityUpgrades || !plain.QualityUpgrades {
		t.Errorf("upgrades allowed: delayed %v, plain %v; want off and on", delayed.QualityUpgrades, plain.QualityUpgrades)
	}
	if len(cache.Snapshot().LibrarySettingValues(plain.ID)) != 0 {
		t.Errorf("a library at the defaults was given rows %v", cache.Snapshot().LibrarySettingValues(plain.ID))
	}
}
