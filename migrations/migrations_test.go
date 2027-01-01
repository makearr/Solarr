package migrations_test

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"log/slog"
	"path/filepath"
	"regexp"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/migrations"
)

var sha256Hex = regexp.MustCompile(`^[0-9a-f]{64}$`)

// Every database starts from one squashed baseline; a mangled marker would make an existing database
// refuse to start (ErrMigrationChanged), so the checksum it carries is checked for shape here.
func TestEveryDatabase_StartsFromABaseline(t *testing.T) {
	for name, load := range map[string]func() (store.Owner, error){
		"settings": migrations.Settings, "jobs": migrations.Jobs, "library": migrations.Library,
		"metadata": migrations.Metadata, "statistics": migrations.Statistics,
	} {
		owner, err := load()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		first := owner.Migrations[0]
		if !sha256Hex.MatchString(first.Replaces) {
			t.Errorf("%s: first migration %d replaces %q, want a sha256 checksum", name, first.Version, first.Replaces)
		}
		for _, later := range owner.Migrations[1:] {
			if later.Replaces != "" {
				t.Errorf("%s: migration %d is a second baseline", name, later.Version)
			}
		}
	}
}

// The baselines shipped in release 2026.11.2.1311: a database that release created recorded these checksums, and any
// change to the file makes it refuse to start (ErrMigrationChanged). Only a release that squashes again changes them.
var shippedBaselines = map[string]string{
	"settings":   "fd830220c0df817c29d246c1a32dfc7f259f528ff89843f23dd80cb56970c3da",
	"jobs":       "b7e8562bf234d5662cbb0540eb28be18605777c113d5751560ffc7561f91e880",
	"library":    "9d75131e522930678e88227fa7c617453d65da0ae7c40a0ca5318b7f3d72a926",
	"metadata":   "db8b1ef811144a2ed924dd744c982aa8b63ef21cc50dc82f0c879b149ce0ec0c",
	"statistics": "7ff5346b3bdc01d91af2e0fafc0c59de54da8944066854ada2c487b8a1fbc469",
}

// Every change file after the baseline that the last release shipped, in order: an upgraded database recorded these
// checksums, so an edit makes it refuse to start (ErrMigrationChanged). A release adds its new files here.
var shippedChangeFiles = map[string][]string{
	"settings":   {"41b0b205eb379f170e98453adaa2be83bbf6f8629ac06ee97f04e39182e2419e", "76de51d38be070cf8d2ef8bd92fe42861745fa40f7b9803f7cb93798a04dfb1f", "13a258e9b684e28039e162610ee3735f1b7b374e0014b6bace5e99597d523b11", "ce96bc00b133ebd9563e2e991912b9ef15d0a1a2d79275f96dae8f2a000878e3"},
	"jobs":       {"f8fbf58d539e409d3c2289031308114ca430f330c782b4eff71401151394d101", "6b257b39a88648ae00b46f9d4a77814d38cb0e4ae47531687874eba7e238d988"},
	"library":    {"c7150bbe707ac36708f97ae9de34d4d620bbeab604b9832518cc8e70cb057511", "eae89c87201f93c71c3416ac7c5daf120a7f33ad7563bedca0db295cdc904604", "3a5a16aaec0921e33ef398dd400012af62a85234967c11890b98ffeeca891ea8"},
	"metadata":   {"74051eaa028d8f3f4764d457de26cde3234787d93a7b20f99b107c610b385657"},
	"statistics": {"d65828b73216f7c942cf4be0f5bc02777a39dadb0ec9ba19bc52ed7b22adfd80"},
}

// Upgrades are owed from the last release only: its baseline and change files unchanged, then at most one more file per database.
func TestEveryDatabase_KeepsTheShippedMigrationsAndOneChangeFile(t *testing.T) {
	for name, load := range map[string]func() (store.Owner, error){
		"settings": migrations.Settings, "jobs": migrations.Jobs, "library": migrations.Library,
		"metadata": migrations.Metadata, "statistics": migrations.Statistics,
	} {
		owner, err := load()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		shipped := append([]string{shippedBaselines[name]}, shippedChangeFiles[name]...)
		for i, want := range shipped {
			if i >= len(owner.Migrations) {
				t.Errorf("%s: shipped migration %d of %d is missing", name, i+1, len(shipped))
				break
			}
			sum := sha256.Sum256([]byte(owner.Migrations[i].Up))
			if got := hex.EncodeToString(sum[:]); got != want {
				t.Errorf("%s: migration %d is %s, but the release shipped %s", name, owner.Migrations[i].Version, got[:12], want[:12])
			}
		}
		if len(owner.Migrations) > len(shipped)+1 {
			t.Errorf("%s: %d migrations after the release, want at most one edited in place", name, len(owner.Migrations)-len(shipped))
		}
	}
}

// A library from the release keeps its fingerprints in their own table, loses the columns nothing wrote, and its *Arr
// runs keep only the items a revert acts on.
func TestLibraryMigration_UpgradesAReleaseDatabase(t *testing.T) {
	ctx := t.Context()
	owner, err := migrations.Library()
	if err != nil {
		t.Fatal(err)
	}
	opened, err := store.Open(ctx, clock.NewFakeAtEpoch(), store.Config{
		Name: "library", Path: filepath.Join(t.TempDir(), "library.db"), ReadPoolSize: 2, Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = opened.Close() })
	release := owner
	release.Migrations = owner.Migrations[:1]
	if err := store.Migrate(ctx, opened, t.TempDir(), release); err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`INSERT INTO media_object (id, size_bytes, quick_hash, audio_fp, first_seen_at) VALUES (1, 10, 'a', x'0102', 1), (2, 10, 'b', NULL, 1)`,
		`INSERT INTO arr_import (id, instance_id, app, state, started_at) VALUES (1, 1, 'sonarr', 'DONE', 1)`,
		`INSERT INTO arr_import_item (import_id, kind, source_id, title, work_created, payload_json, created_at) VALUES
		 (1, 'series', '1', 'Created', 1, NULL, 1), (1, 'series', '2', 'Matched', 0, NULL, 1), (1, 'series', '3', 'Parked', 0, '{}', 1)`,
	} {
		if _, err := opened.Read().ExecContext(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Migrate(ctx, opened, t.TempDir(), owner); err != nil {
		t.Fatal(err)
	}
	read := func(query string) []string { return queryStrings(ctx, t, opened.Read(), query) }
	if got := read(`SELECT media_object_id || ':' || hex(audio_fp) FROM media_object_fingerprint`); !slices.Equal(got, []string{"1:0102"}) {
		t.Errorf("fingerprints = %v, want object 1's", got)
	}
	if got := read(`SELECT name FROM pragma_table_info('media_object') WHERE name IN ('audio_fp', 'fingerprinted_at', 'content_hash')`); len(got) != 0 {
		t.Errorf("media_object still has %v", got)
	}
	if got := read(`SELECT title FROM arr_import_item ORDER BY id`); !slices.Equal(got, []string{"Created", "Parked"}) {
		t.Errorf("arr import items = %v, want Created and Parked", got)
	}
}

// A foreign key column without an index makes every delete of the parent row scan the whole child table.
func TestEveryForeignKeyColumn_LeadsAnIndex(t *testing.T) {
	// Configuration tables hold a few dozen rows, so the scan costs nothing.
	const configuration = "settings.db holds a few dozen rows per table"
	allowed := map[string]string{}
	for _, column := range []string{
		"category.library_id", "category.quality_cutoff_profile_id", "category.naming_profile_id",
		"category.language_profile_id", "category.quality_profile_id",
		"import_list.quality_profile_id", "download_folder.category_id", "category_quality_profile.quality_profile_id",
		"arr_instance.category_id", "quality_target.profile_id", "category_target.target_id",
	} {
		allowed["settings."+column] = configuration
	}

	for name, load := range map[string]func() (store.Owner, error){
		"settings": migrations.Settings, "jobs": migrations.Jobs, "library": migrations.Library,
		"metadata": migrations.Metadata, "statistics": migrations.Statistics,
	} {
		owner, err := load()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		opened, err := store.Open(t.Context(), clock.NewFakeAtEpoch(), store.Config{
			Name: name, Path: filepath.Join(t.TempDir(), name+".db"), ReadPoolSize: 2,
			Logger: slog.New(slog.DiscardHandler),
		})
		if err != nil {
			t.Fatalf("%s: open: %v", name, err)
		}
		t.Cleanup(func() { _ = opened.Close() })
		if err := store.Migrate(t.Context(), opened, t.TempDir(), owner); err != nil {
			t.Fatalf("%s: migrate: %v", name, err)
		}
		for _, missing := range unindexedForeignKeys(t.Context(), t, opened.Read()) {
			if _, ok := allowed[name+"."+missing]; !ok {
				t.Errorf("%s: foreign key column %s leads no index", name, missing)
			}
		}
	}
}

func unindexedForeignKeys(ctx context.Context, t *testing.T, db *sql.DB) []string {
	t.Helper()
	tables := queryStrings(ctx, t, db, "SELECT name FROM sqlite_schema WHERE type = 'table' AND name NOT LIKE 'sqlite_%'")
	var missing []string
	for _, table := range tables {
		columns := queryStrings(ctx, t, db, "SELECT \"from\" FROM pragma_foreign_key_list(?)", table)
		for _, column := range columns {
			var leading int
			err := db.QueryRowContext(ctx, `SELECT count(*) FROM pragma_index_list(?1) AS list
				JOIN pragma_index_info(list.name) AS info ON info.seqno = 0 WHERE info.name = ?2`, table, column).Scan(&leading)
			if err != nil {
				t.Fatal(err)
			}
			var primary int
			err = db.QueryRowContext(ctx, `SELECT count(*) FROM pragma_table_info(?1)
				WHERE name = ?2 AND pk = 1 AND (SELECT count(*) FROM pragma_table_info(?1) WHERE pk > 0) = 1`, table, column).Scan(&primary)
			if err != nil {
				t.Fatal(err)
			}
			if leading+primary == 0 {
				missing = append(missing, table+"."+column)
			}
		}
	}
	return missing
}

func queryStrings(ctx context.Context, t *testing.T, db *sql.DB, query string, arguments ...any) []string {
	t.Helper()
	rows, err := db.QueryContext(ctx, query, arguments...)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var values []string
	for rows.Next() {
		var value string
		if err := rows.Scan(&value); err != nil {
			t.Fatal(err)
		}
		values = append(values, value)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return values
}

// The TMDB chart import lists become Discover settings, popular as trending; other lists and libraries are left alone.
func TestSettingsMigration_FoldsChartListsIntoDiscover(t *testing.T) {
	ctx := t.Context()
	owner, err := migrations.Settings()
	if err != nil {
		t.Fatal(err)
	}
	opened, err := store.Open(ctx, clock.NewFakeAtEpoch(), store.Config{
		Name: "settings", Path: filepath.Join(t.TempDir(), "settings.db"), ReadPoolSize: 2, Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = opened.Close() })
	before := owner
	before.Migrations = owner.Migrations[:1]
	if err := store.Migrate(ctx, opened, t.TempDir(), before); err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`INSERT INTO category (id, media_type, name, monitor_release_types) VALUES (1, 'tv', 'Shows', ''), (2, 'tv', 'Anime', ''), (3, 'tv', 'Other', '')`,
		`INSERT INTO import_list (category_id, name, type, enabled, search_on_add) VALUES
		 (1, 'Trending', 'tmdb_trending_tv', 1, 1), (1, 'Popular', 'tmdb_popular_tv', 1, 0),
		 (2, 'Popular', 'tmdb_popular_tv', 0, 0), (3, 'Mine', 'tmdb_list', 1, 0)`,
	} {
		if _, err := opened.Read().ExecContext(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Migrate(ctx, opened, t.TempDir(), owner); err != nil {
		t.Fatal(err)
	}
	read := func(query string) []string { return queryStrings(ctx, t, opened.Read(), query) }
	if got, want := read(`SELECT category_id || ':' || enabled || ':' || auto_add || ':' || auto_add_search FROM category_discover ORDER BY category_id`), []string{"1:1:1:1", "2:1:0:0"}; !slices.Equal(got, want) {
		t.Errorf("category_discover = %v, want %v", got, want)
	}
	if got, want := read(`SELECT category_id || ':' || type FROM category_discover_type ORDER BY category_id`), []string{"1:trending", "2:trending"}; !slices.Equal(got, want) {
		t.Errorf("category_discover_type = %v, want %v", got, want)
	}
	if got := read(`SELECT value_json FROM instance_setting WHERE key = 'discover.enabled'`); !slices.Equal(got, []string{"true"}) {
		t.Errorf("discover.enabled = %v", got)
	}
	if got := read(`SELECT name FROM import_list ORDER BY name`); !slices.Equal(got, []string{"Mine"}) {
		t.Errorf("import lists left = %v", got)
	}
	if got := read(`SELECT name FROM sqlite_master WHERE name = 'discovery_job'`); len(got) != 0 {
		t.Errorf("discovery_job still exists: %v", got)
	}
}

// The libraries' forced rule moves to the profiles they use: "also" asks for a search, and libraries that disagree leave "keep".
func TestSettingsMigration_MovesTheForcedSubtitleRuleToTheProfiles(t *testing.T) {
	ctx := t.Context()
	owner, err := migrations.Settings()
	if err != nil {
		t.Fatal(err)
	}
	opened, err := store.Open(ctx, clock.NewFakeAtEpoch(), store.Config{
		Name: "settings", Path: filepath.Join(t.TempDir(), "settings.db"), ReadPoolSize: 2, Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = opened.Close() })
	before := owner
	before.Migrations = owner.Migrations[:len(owner.Migrations)-1]
	if err := store.Migrate(ctx, opened, t.TempDir(), before); err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`INSERT INTO quality_profile (id, name, rules_json, upgrade_json, media_type) VALUES
		 (101, 'Searched', '{}', '{}', 'movie'), (102, 'Ignored', '{}', '{}', 'movie'), (103, 'Shared', '{}', '{}', 'movie'), (104, 'Unused', '{}', '{}', 'movie')`,
		`INSERT INTO category (id, media_type, name, monitor_release_types) VALUES (1, 'movie', 'A', ''), (2, 'movie', 'B', ''), (3, 'movie', 'C', ''), (4, 'movie', 'D', '')`,
		`INSERT INTO category_subtitle (category_id, forced) VALUES (1, 'also'), (2, 'ignore'), (3, 'also'), (4, 'ignore')`,
		`INSERT INTO library_setting (category_id, key, value_json) VALUES
		 (1, 'quality.profiles', '[101]'), (2, 'quality.profiles', '[102]'), (3, 'quality.profiles', '[103]'), (4, 'quality.profiles', '[103]')`,
	} {
		if _, err := opened.Read().ExecContext(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Migrate(ctx, opened, t.TempDir(), owner); err != nil {
		t.Fatal(err)
	}
	got := queryStrings(ctx, t, opened.Read(), `SELECT id || ':' || subtitle_forced FROM quality_profile WHERE id > 100 ORDER BY id`)
	if want := []string{"101:keep_search", "102:keep", "103:keep", "104:keep"}; !slices.Equal(got, want) {
		t.Errorf("subtitle_forced = %v, want %v", got, want)
	}
}

// A library judged by its target alone moves its subtitle rules to the target, one with a profile to the profile.
func TestSettingsMigration_MovesSubtitleRulesToWhatTheLibraryIsJudgedBy(t *testing.T) {
	ctx := t.Context()
	owner, err := migrations.Settings()
	if err != nil {
		t.Fatal(err)
	}
	opened, err := store.Open(ctx, clock.NewFakeAtEpoch(), store.Config{
		Name: "settings", Path: filepath.Join(t.TempDir(), "settings.db"), ReadPoolSize: 2, Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = opened.Close() })
	before := owner
	before.Migrations = owner.Migrations[:len(owner.Migrations)-1]
	if err := store.Migrate(ctx, opened, t.TempDir(), before); err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`INSERT INTO quality_target (id, name, media_type) VALUES (901, 'Own', 'video'), (902, 'Typed', 'video'), (903, 'Split', 'video'), (904, 'Beside', 'video')`,
		`INSERT INTO quality_profile (id, name, rules_json, upgrade_json, media_type) VALUES (901, 'Listed', '{}', '{}', 'movie')`,
		`INSERT INTO category (id, media_type, name, monitor_release_types) VALUES (1, 'movie', 'A', ''), (2, 'tv', 'B', ''), (3, 'movie', 'C', ''), (4, 'movie', 'D', ''), (5, 'movie', 'E', '')`,
		`INSERT INTO category_target (category_id, target_id) VALUES (1, 901), (3, 903), (4, 903), (5, 904)`,
		`INSERT INTO library_setting (category_id, key, value_json) VALUES (5, 'quality.profiles', '[901]')`,
		`INSERT INTO instance_setting (key, value_json, updated_at) VALUES ('library.type_defaults', '{"tv":{"target_id":902}}', 1)`,
		`INSERT INTO category_subtitle (category_id, forced, hearing_impaired) VALUES (1, 'also', 'only'), (2, 'also', 'ignore'), (3, 'also', 'any'), (4, 'ignore', 'any'), (5, 'also', 'any')`,
	} {
		if _, err := opened.Read().ExecContext(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Migrate(ctx, opened, t.TempDir(), owner); err != nil {
		t.Fatal(err)
	}
	read := func(query string) []string { return queryStrings(ctx, t, opened.Read(), query) }
	if got, want := read(`SELECT id || ':' || subtitle_forced || ':' || subtitle_hearing_impaired FROM quality_target WHERE id > 900 ORDER BY id`),
		[]string{"901:keep_search:prefer", "902:keep_search:drop", "903:keep:fallback", "904:keep:fallback"}; !slices.Equal(got, want) {
		t.Errorf("targets = %v, want %v", got, want)
	}
	if got, want := read(`SELECT subtitle_forced FROM quality_profile WHERE id = 901`), []string{"keep_search"}; !slices.Equal(got, want) {
		t.Errorf("profile = %v, want %v", got, want)
	}
	if got := read(`SELECT name FROM sqlite_master WHERE name = 'subtitle_move'`); len(got) != 0 {
		t.Errorf("the working table is left: %v", got)
	}
}
