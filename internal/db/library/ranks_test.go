package library_test

import (
	"database/sql"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/metadata/metaresolve"
)

func winner(t *testing.T, opened *store.Store, workID int64, field string) string {
	t.Helper()
	var value string
	err := opened.Read().QueryRowContext(t.Context(), "SELECT f.value FROM work_field f WHERE f.work_id = ? AND f.field = ? ORDER BY "+
		metaresolve.OrderSQL("f")+" LIMIT 1", workID, field).Scan(&value)
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func placeAll(t *testing.T, opened *store.Store, ranks ...library.ProviderRank) {
	t.Helper()
	if err := library.SetProviderRanks(t.Context(), opened, ranks); err != nil {
		t.Fatal(err)
	}
	if err := library.PlaceValues(t.Context(), opened); err != nil {
		t.Fatal(err)
	}
	if due, err := library.ProviderOrderDue(t.Context(), opened, ranks); err != nil || due {
		t.Fatalf("still due %v, %v", due, err)
	}
}

// The pass places stored values again when the order changes, a work joining a library takes its place at once, and a
// place alone is no change a paired instance sees.
func TestProviderOrderPlacesValues(t *testing.T) {
	opened, queries := newLibrary(t)
	execute(t, opened, `INSERT INTO work (id, media_type, canonical_title, sort_title, added_at, updated_at) VALUES (1, 'tv', 'Example', 'example', 1, 1)`)
	execute(t, opened, `INSERT INTO work_field (work_id, field, provider, value, fetched_at) VALUES
		(1, 'status', 'first', 'ended', 100), (1, 'status', 'second', 'continuing', 200)`)
	ranks := []library.ProviderRank{{Provider: "first", CategoryID: 7, Rank: 1}, {Provider: "second", CategoryID: 7, Rank: 2}}
	check := func(want string) {
		t.Helper()
		if got := winner(t, opened, 1, "status"); got != want {
			t.Errorf("status %s, want %s", got, want)
		}
	}
	placeAll(t, opened, ranks...)
	check("continuing") // In no library yet: the newest.
	if _, err := library.NewChangeLog(opened).Number(t.Context()); err != nil {
		t.Fatal(err)
	}
	execute(t, opened, `INSERT INTO desired_item (id, work_id, category_id, profile_id, state) VALUES (1, 1, 7, 1, 'MISSING')`)
	check("ended")
	if _, err := library.NewChangeLog(opened).Number(t.Context()); err != nil {
		t.Fatal(err)
	}
	before, err := queries.ChangeSeqOfWork(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	// "first" switched off.
	placeAll(t, opened, library.ProviderRank{Provider: "second", CategoryID: 7, Rank: 1})
	check("continuing")
	placeAll(t, opened, ranks...)
	check("ended")
	if _, err := library.NewChangeLog(opened).Number(t.Context()); err != nil {
		t.Fatal(err)
	}
	if after, err := queries.ChangeSeqOfWork(t.Context(), 1); err != nil || after != before {
		t.Errorf("placing moved the change mark from %d to %d (%v)", before, after, err)
	}
	execute(t, opened, `DELETE FROM desired_item`)
	check("continuing")
	var pass int64
	if err := opened.Read().QueryRowContext(t.Context(), "SELECT after_work_id FROM provider_rank_pass").Scan(&pass); err != sql.ErrNoRows {
		t.Errorf("a finished pass stayed: %d %v", pass, err)
	}
}
