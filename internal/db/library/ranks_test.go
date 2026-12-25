package library_test

import (
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/metadata/metaresolve"
)

// The SQL order and Resolve agree: without ranks the newest wins, with them the person's order, and a value its provider
// stopped delivering falls back.
func TestProviderRanksOrderFields(t *testing.T) {
	opened, _ := newLibrary(t)
	execute(t, opened, `INSERT INTO work (id, media_type, canonical_title, sort_title, added_at, updated_at) VALUES (1, 'tv', 'Example', 'example', 1, 1)`)
	execute(t, opened, `INSERT INTO desired_item (work_id, category_id, profile_id, state) VALUES (1, 7, 1, 'MISSING')`)
	execute(t, opened, `INSERT INTO work_field (work_id, field, provider, value, fetched_at) VALUES
		(1, 'status', 'first', 'ended', 10000), (1, 'status', 'second', 'continuing', 20000),
		(1, 'network', 'first', 'Old Channel', 1000), (1, 'network', 'second', 'New Channel', 900)`)
	winner := func(field string) string {
		t.Helper()
		var value string
		err := opened.Read().QueryRowContext(t.Context(), "SELECT f.value FROM work_field f WHERE f.work_id = 1 AND f.field = ? ORDER BY "+
			metaresolve.OrderSQL("f")+" LIMIT 1", field).Scan(&value)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	check := func(status, network string) {
		t.Helper()
		if got := [2]string{winner("status"), winner("network")}; got != [2]string{status, network} {
			t.Errorf("got %v, want %s and %s", got, status, network)
		}
	}

	check("continuing", "Old Channel")
	ranks := []library.ProviderRank{{Provider: "second", CategoryID: 7, Rank: 2}, {Provider: "first", CategoryID: 7, Rank: 1}}
	for range 2 {
		if err := library.SetProviderRanks(t.Context(), opened, ranks); err != nil {
			t.Fatal(err)
		}
	}
	// "first" last answered with the status, so its older network no longer counts for its place.
	check("ended", "Old Channel")
	if err := library.SetProviderRanks(t.Context(), opened, []library.ProviderRank{{Provider: "second", CategoryID: 7, Rank: 1}}); err != nil {
		t.Fatal(err)
	}
	check("continuing", "Old Channel")
	if err := library.SetProviderRanks(t.Context(), opened, nil); err != nil {
		t.Fatal(err)
	}
	check("continuing", "Old Channel")
}
