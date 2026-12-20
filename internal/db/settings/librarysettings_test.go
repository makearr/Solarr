package settings_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/goccy/go-yaml"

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
			`INSERT INTO category (media_type, name, priority_rank, kind, preferred_protocol, protocol_delay_minutes, quality_upgrades, monitor_discovered, tv_monitor, search_share, max_age, allow_unrated, monitor_release_types) VALUES ('music', 'Delayed', 10, 'music', 'torrent', 45, 0, 'none', 'all', 5, 13, 1, '["Album"]')`,
			`INSERT INTO category (media_type, name, priority_rank, kind) VALUES ('music', 'Plain', 11, 'music')`,
			`INSERT INTO quality_profile (id, name, rules_json, upgrade_json) VALUES (501, 'First', '{}', '{}'), (502, 'Second', '{}', '{}')`,
			`INSERT INTO language_profile (id, name, audio_preferred_json) VALUES (601, 'Languages', '["en"]')`,
			`INSERT INTO category_quality_profile (category_id, quality_profile_id, ord) SELECT id, 502, 0 FROM category WHERE name = 'Delayed'`,
			`INSERT INTO category_quality_profile (category_id, quality_profile_id, ord) SELECT id, 501, 1 FROM category WHERE name = 'Delayed'`,
			`UPDATE category SET quality_profile_id = 502, quality_cutoff_profile_id = 501, language_profile_id = 601 WHERE name = 'Delayed'`,
			`INSERT INTO category_file_management (category_id, propers_repacks, delete_empty_folders, chmod_folder, import_extra_files, extra_file_extensions, shared_file_fallback, write_ids_to_tags, embed_cover_in_tags, merge_artist_aliases) SELECT id, 'do_not_upgrade', 1, '775', 0, '["nfo"]', 'symlink', 0, 1, 1 FROM category WHERE name = 'Delayed'`,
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
	if delayed.MonitorDiscovered != "none" || delayed.TVMonitor != "all" || delayed.SearchShare != 5 || delayed.MaxAge == nil || *delayed.MaxAge != 13 || !delayed.AllowUnrated || !reflect.DeepEqual(delayed.MonitorReleaseTypes, []string{"Album"}) {
		t.Errorf("upgraded group 1 = %+v, want the row's values", delayed)
	}
	if plain.MonitorDiscovered != "monitored" || plain.SearchShare != 1 || plain.MaxAge != nil || !reflect.DeepEqual(plain.MonitorReleaseTypes, settings.DefaultMonitorReleaseTypes) {
		t.Errorf("a library at the defaults reads %+v", plain)
	}
	files := delayed.FileManagement
	if files.PropersRepacks != settings.PropersDoNotUpgrade || !files.DeleteEmptyFolders || files.ChmodFolder != "775" || files.ExtraFiles.Import == nil || *files.ExtraFiles.Import ||
		!reflect.DeepEqual(files.ExtraFiles.Extensions, []string{"nfo"}) || files.SharedFileFallback != settings.SharedFileSymlink || files.RescanAfterRefresh != settings.RescanAlways ||
		files.Tagging.WriteIDs || !files.Tagging.EmbedCover || !files.MergeArtistAliases || files.Tagging.Navidrome {
		t.Errorf("upgraded file management = %+v, want the row's values", files)
	}
	if !reflect.DeepEqual(delayed.QualityProfileIDs, []int64{502, 501}) || delayed.QualityProfileID == nil || *delayed.QualityProfileID != 502 ||
		delayed.QualityCutoffID == nil || *delayed.QualityCutoffID != 501 || delayed.LanguageProfileID == nil || *delayed.LanguageProfileID != 601 {
		t.Errorf("upgraded profiles = %v first %v cutoff %v language %v, want [502 501], 502, 501, 601",
			delayed.QualityProfileIDs, delayed.QualityProfileID, delayed.QualityCutoffID, delayed.LanguageProfileID)
	}
	if err := cache.DeleteQualityProfile(t.Context(), 502); !errors.Is(err, settings.ErrInUse) {
		t.Errorf("deleting a profile the upgraded library lists = %v, want ErrInUse", err)
	}
	if err := cache.DeleteLanguageProfile(t.Context(), 601); !errors.Is(err, settings.ErrInUse) {
		t.Errorf("deleting the language profile the upgraded library uses = %v, want ErrInUse", err)
	}
	if delayed.QualityUpgrades || !plain.QualityUpgrades {
		t.Errorf("upgrades allowed: delayed %v, plain %v; want off and on", delayed.QualityUpgrades, plain.QualityUpgrades)
	}
	if len(cache.Snapshot().LibrarySettingValues(plain.ID)) != 0 {
		t.Errorf("a library at the defaults was given rows %v", cache.Snapshot().LibrarySettingValues(plain.ID))
	}
}

// The scalars of a library survive an export and an import, and a document of the last release still sets them.
func TestLibrarySettings_AllGroupsSurviveAnExportImportAndAnOldDocumentStillSetsThem(t *testing.T) {
	cache, _ := newCache(t)
	music := mustCategory(t, cache, "music", "Music", 10)
	thirteen := int64(13)
	if err := cache.SetCategoryMonitorDiscovered(t.Context(), music.ID, settings.MonitorDiscoveredNone); err != nil {
		t.Fatal(err)
	}
	if err := cache.SetCategoryMonitorReleaseTypes(t.Context(), music.ID, []string{"Album", "Live"}); err != nil {
		t.Fatal(err)
	}
	if _, err := cache.SetCategoryTVMonitor(t.Context(), music.ID, settings.TVMonitorAll); err != nil {
		t.Fatal(err)
	}
	if _, err := cache.SetCategoryRatingLimit(t.Context(), music.ID, &thirteen, true); err != nil {
		t.Fatal(err)
	}
	if err := cache.SetCategorySearchShare(t.Context(), music.ID, 7); err != nil {
		t.Fatal(err)
	}
	encoded, err := yaml.Marshal(cache.Export())
	if err != nil {
		t.Fatal(err)
	}
	var decoded settings.Document
	if err := yaml.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	fresh, freshClock := newCache(t)
	if err := fresh.Import(t.Context(), freshClock, netip.Addr{}, decoded); err != nil {
		t.Fatal(err)
	}
	again, err := yaml.Marshal(fresh.Export())
	if err != nil || string(again) != string(encoded) {
		t.Errorf("a second export differs (%v):\n%s\nwant\n%s", err, again, encoded)
	}
	var got settings.Category
	for _, category := range fresh.Snapshot().Categories() {
		if category.Name == "Music" {
			got = category
		}
	}
	if got.MonitorDiscovered != "none" || got.TVMonitor != "all" || got.SearchShare != 7 || got.MaxAge == nil || *got.MaxAge != 13 || !got.AllowUnrated || !reflect.DeepEqual(got.MonitorReleaseTypes, []string{"Album", "Live"}) {
		t.Errorf("imported %+v, want every scalar back", got)
	}

	old := `version: 1
categories:
  - media_type: tv
    name: Old
    priority_rank: 10
    monitor_discovered: unmonitored
    tv_monitor: none
    search_share: 4
`
	var document settings.Document
	if err := yaml.Unmarshal([]byte(old), &document); err != nil {
		t.Fatal(err)
	}
	oldCache, oldClock := newCache(t)
	if err := oldCache.Import(t.Context(), oldClock, netip.Addr{}, document); err != nil {
		t.Fatal(err)
	}
	for _, category := range oldCache.Snapshot().Categories() {
		if category.Name == "Old" && (category.MonitorDiscovered != "unmonitored" || category.TVMonitor != "none" || category.SearchShare != 4) {
			t.Errorf("old document gave %+v, want its three values", category)
		}
	}
}

// A file-management value off its default is one row per key; back at the default the rows are gone.
func TestLibrarySettings_FileManagementKeepsOneRowPerChangedKey(t *testing.T) {
	cache, _ := newCache(t)
	music := mustCategory(t, cache, "music", "Music", 10)
	files := settings.DefaultFileManagement
	files.ChmodFolder = "775"
	on := true
	files.ExtraFiles.Import = &on
	if err := cache.SetCategoryFileManagement(t.Context(), music.ID, files); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"files.chmod_folder": `"775"`, "files.import_extra_files": "true"}
	files.Tagging.EmbedCover = true
	want["tagging.embed_cover_in_tags"] = "true"
	if err := cache.SetCategoryFileManagement(t.Context(), music.ID, files); err != nil {
		t.Fatal(err)
	}
	if got := cache.Snapshot().LibrarySettingValues(music.ID); !reflect.DeepEqual(got, want) {
		t.Errorf("rows = %v, want %v", got, want)
	}
	if err := cache.SetLibrarySettings(t.Context(), music.ID, map[string]json.RawMessage{"files.chmod_folder": json.RawMessage(`"700"`)}); err != nil {
		t.Fatal(err)
	}
	for _, category := range cache.Snapshot().Categories() {
		if category.ID == music.ID && category.FileManagement.ChmodFolder != "700" {
			t.Errorf("folder mode after a settings patch = %q, want 700", category.FileManagement.ChmodFolder)
		}
	}
	if err := cache.SetCategoryFileManagement(t.Context(), music.ID, settings.DefaultFileManagement); err != nil {
		t.Fatal(err)
	}
	if got := cache.Snapshot().LibrarySettingValues(music.ID); len(got) != 0 {
		t.Errorf("rows after the defaults = %v, want none", got)
	}
}

// A media module's keys are registered at start; an export of the last build that held them in file_management still sets them.
func TestLibrarySettings_AModulesKeysRoundTripAndAnOldDocumentStillSetsThem(t *testing.T) {
	settings.RegisterLibrarySettings(
		settings.LibrarySettingDef{Key: settings.MonitorNewSeasonsKeyID, Kind: settings.KindBool, Section: "files", Default: "true", MediaTypes: []string{"tv"}},
		settings.LibrarySettingDef{Key: settings.EpisodeTitleRequiredKeyID, Kind: settings.KindString, Section: "files", Default: `"always"`, Choices: []string{"always", "bulk_season", "never"}, MediaTypes: []string{"tv"}},
	)
	cache, clk := newCache(t)
	series := mustCategory(t, cache, "tv", "Series", 10)
	if err := cache.SetLibrarySettings(t.Context(), series.ID, map[string]json.RawMessage{
		settings.MonitorNewSeasonsKeyID: json.RawMessage("false"), settings.EpisodeTitleRequiredKeyID: json.RawMessage(`"never"`),
	}); err != nil {
		t.Fatal(err)
	}
	exported := cache.Export()
	encoded, err := yaml.Marshal(exported)
	if err != nil {
		t.Fatal(err)
	}
	var decoded settings.Document
	if err := yaml.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	fresh, freshClock := newCache(t)
	if err := fresh.Import(t.Context(), freshClock, netip.Addr{}, decoded); err != nil {
		t.Fatal(err)
	}
	got := fresh.Snapshot().Categories()[0]
	if saved, _ := got.SavedLibraryValue(settings.MonitorNewSeasonsKeyID); saved != "false" {
		t.Errorf("monitor new seasons after a round trip = %q, want false", saved)
	}
	if saved, _ := got.SavedLibraryValue(settings.EpisodeTitleRequiredKeyID); saved != `"never"` {
		t.Errorf("episode title required after a round trip = %q, want \"never\"", saved)
	}
	_ = clk
	old := `version: 1
categories:
  - media_type: tv
    name: Series
    priority_rank: 10
    file_management:
      propers_repacks: prefer_and_upgrade
      rescan_after_refresh: always
      change_file_date: none
      chmod_folder: "755"
      ignore_new_seasons: true
      episode_title_required: bulk_season
`
	var legacy settings.Document
	if err := yaml.Unmarshal([]byte(old), &legacy); err != nil {
		t.Fatal(err)
	}
	again, againClock := newCache(t)
	if err := again.Import(t.Context(), againClock, netip.Addr{}, legacy); err != nil {
		t.Fatal(err)
	}
	read := again.Snapshot().Categories()[0]
	if saved, _ := read.SavedLibraryValue(settings.MonitorNewSeasonsKeyID); saved != "false" {
		t.Errorf("an old export's ignore_new_seasons became monitor_new_seasons = %q, want false", saved)
	}
	if saved, _ := read.SavedLibraryValue(settings.EpisodeTitleRequiredKeyID); saved != `"bulk_season"` {
		t.Errorf("an old export's episode_title_required = %q, want bulk_season", saved)
	}
}
