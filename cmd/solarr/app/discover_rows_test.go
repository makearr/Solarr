package app

import (
	"context"
	"database/sql"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/storetest"
	"github.com/makearr/Solarr/internal/media/tv"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/migrations"
)

func TestNewSeasonsAreThoseOfHeldWorksThatStartedLatelyOrAreAnnounced(t *testing.T) {
	directory := t.TempDir()
	backups := filepath.Join(directory, "backups")
	if err := os.MkdirAll(backups, 0o755); err != nil {
		t.Fatal(err)
	}
	opened, err := storetest.Open(t, clock.NewFakeAtEpoch(), store.Config{Name: "library", Path: filepath.Join(directory, "library.db"), Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = opened.Close() })
	owner, err := migrations.Library()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(t.Context(), opened, backups, owner); err != nil {
		t.Fatal(err)
	}
	err = opened.Write(t.Context(), store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		for _, statement := range []string{
			`INSERT INTO work (id, media_type, canonical_title, sort_title, original_language, year, added_at, updated_at) VALUES
			  (1, 'tv', 'Recent', 'r', 'en', 2020, 1, 1), (2, 'tv', 'Announced', 'a', 'en', 2021, 1, 1), (3, 'tv', 'Old', 'o', 'en', 2000, 1, 1),
			  (4, 'tv', 'First', 'f', 'en', 2027, 1, 1), (5, 'tv', 'Elsewhere', 'e', 'en', 2020, 1, 1)`,
			`INSERT INTO desired_item (work_id, category_id, profile_id, state) VALUES (1, 1, 1, 'MISSING'), (2, 1, 1, 'MISSING'), (3, 1, 1, 'MISSING'), (4, 1, 1, 'MISSING'), (5, 2, 1, 'MISSING')`,
			`INSERT INTO work_part (work_id, media_ref, sort_key, date) VALUES
			  (1, 's01:e01', 's0001e0001', '2026-01-01'), (1, 's02:e01', 's0002e0001', '2026-12-01'), (1, 's02:e02', 's0002e0002', '2026-12-08'), (1, 's03:e01', 's0003e0001', '2026-12-31'),
			  (2, 's01:e01', 's0001e0001', '2026-03-01'), (2, 's02:e01', 's0002e0001', NULL),
			  (3, 's01:e01', 's0001e0001', '2001-01-01'), (3, 's02:e01', 's0002e0001', '2002-01-01'), (3, 's03:e01', 's0003e0001', NULL),
			  (4, 's01:e01', 's0001e0001', '2027-01-01'), (4, 's00:e01', 's0000e0001', '2027-01-01'),
			  (5, 's02:e01', 's0002e0001', '2026-12-01')`,
		} {
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := newSeasons(t.Context(), opened, tv.Module{}, 1, time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	item := func(id, year int64, title string, season int64, date string) apiserver.DiscoverItem {
		return apiserver.DiscoverItem{ID: id, CategoryID: 1, WorkID: id, Title: title, Year: year, Season: season, SeasonDate: date,
			Types: []string{"new_season"}, Genres: []string{}, Age: -1}
	}
	if want := []apiserver.DiscoverItem{item(2, 2021, "Announced", 2, ""), item(1, 2020, "Recent", 3, "2026-12-31")}; !reflect.DeepEqual(got, want) {
		t.Errorf("new seasons = %+v, want %+v", got, want)
	}
	if held, err := library.NewRecommendations(opened).HeldNetworks(t.Context(), 1, "tmdb", 10); err != nil || len(held) != 0 {
		t.Errorf("networks of none = %v, %v", held, err)
	}
	err = opened.Write(t.Context(), store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		for _, statement := range []string{
			`INSERT INTO organisation (id, name, sort_name, kind) VALUES (1, 'Net', 'net', 'network'), (2, 'Far Net', 'far net', 'network'), (3, 'Studio', 'studio', 'studio')`,
			`INSERT INTO organisation_external_id (provider, external_id, organisation_id) VALUES ('tmdb', '9', 1), ('tvdb', '90', 1), ('tmdb', '8', 2), ('tmdb', '7', 3)`,
			`INSERT INTO work_organisation (work_id, organisation_id, role) VALUES (1, 1, 'network'), (2, 1, 'network'), (5, 2, 'network'), (1, 3, 'studio')`,
		} {
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []library.NamedID{{ExternalID: "9", Name: "Net"}}
	if held, err := library.NewRecommendations(opened).HeldNetworks(t.Context(), 1, "tmdb", 10); err != nil || !reflect.DeepEqual(held, want) {
		t.Errorf("networks = %+v, %v", held, err)
	}
}
