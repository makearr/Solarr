package acquire

import (
	"context"
	"database/sql"
	"slices"
	"testing"

	"github.com/makearr/Solarr/cmd/solarr/adapters/adaptertest"
	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/statistics"
	"github.com/makearr/Solarr/internal/db/statistics/statisticstest"
	"github.com/makearr/Solarr/internal/db/store"
)

// One work in two libraries: a caller who may read one sees nothing of the other, from either database.
func TestTimeline_ShowsOnlyTheLibrariesTheCallerMaySee(t *testing.T) {
	lib, stats := adaptertest.NewLibrary(t), statisticstest.Open(t)
	exec := func(target *store.Store, statements ...string) {
		t.Helper()
		err := target.Write(t.Context(), store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
			for _, statement := range statements {
				if _, err := tx.ExecContext(ctx, statement); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	exec(lib,
		"INSERT INTO work (id, media_type, canonical_title, sort_title, added_at, updated_at) VALUES (1, 'music', 'A', 'a', 10, 10)",
		"INSERT INTO desired_item (id, work_id, category_id, profile_id, state) VALUES (1, 1, 3, 1, 'MISSING'), (2, 1, 4, 1, 'PARTIAL')",
		"INSERT INTO item_search (desired_item_id, at, result) VALUES (1, 20, 'nothing'), (2, 21, 'unanswered')",
	)
	exec(stats,
		"INSERT INTO candidate (id, indexer_id, guid, title, protocol, download_url, source, first_seen_at, expires_at) VALUES (1, 1, 'g', 'Shown', 'usenet', 'u', 's', 1, 99), (2, 1, 'h', 'Hidden', 'usenet', 'u', 's', 1, 99)",
		`INSERT INTO candidate_decision (candidate_id, desired_item_id, outcome, score, components_json, rejections_json, decided_at) VALUES (1, 1, 'REJECT', 0, '[]', '[{"Rule":"size"},{"Rule":"size"}]', 30), (2, 2, 'REJECT', 0, '[]', '[]', 31)`,
		"INSERT INTO history (at, kind, category_id, work_id, release_title) VALUES (40, 'download.grabbed', 3, 1, 'Shown'), (41, 'download.grabbed', 4, 1, 'Hidden')",
	)
	timeline := Timeline{Library: library.NewTimeline(library.NewDesired(lib)), Statistics: statistics.NewTimeline(stats)}

	rows, err := timeline.Events(t.Context(), 1, func(categoryID int64) bool { return categoryID == 3 }, apiserver.TimelineCursor{}, 10)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, row := range rows {
		got = append(got, row.Kind+" "+row.Code+" "+row.Detail+" "+row.Title)
	}
	want := []string{"history grabbed  Shown", "release REJECT size Shown", "search nothing  ", "added   "}
	if !slices.Equal(got, want) {
		t.Errorf("events = %q, want %q", got, want)
	}
	last := rows[1]
	rest, err := timeline.Events(t.Context(), 1, func(int64) bool { return true },
		apiserver.TimelineCursor{At: last.At, Kind: last.KindIndex, ID: last.ID}, 1)
	if err != nil || len(rest) != 1 || rest[0].Code != "unanswered" {
		t.Errorf("next page = %+v, %v", rest, err)
	}
}
