package statistics_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/statistics"
	"github.com/makearr/Solarr/internal/db/statistics/statisticstest"
)

// Requests and results add up over the window per indexer, and a day past it is gone.
func TestIndexerUse_SumsTheWindowAndDropsOlderDays(t *testing.T) {
	rollup := statistics.NewRollup(statisticstest.Open(t))
	now := time.Unix(1_800_000_000, 0)
	add := func(id, queries, results int64, ago int) {
		t.Helper()
		if err := rollup.AddIndexerUse(t.Context(), id, statistics.IndexerUse{Queries: queries, Results: results}, now.AddDate(0, 0, -ago)); err != nil {
			t.Fatal(err)
		}
	}
	add(1, 9, 90, statistics.IndexerUseDays)
	add(1, 2, 10, 29)
	add(1, 3, 5, 0)
	add(1, 1, 1, 0)
	add(2, 4, 0, 0)
	got, err := rollup.IndexerUsage(t.Context(), now)
	if err != nil {
		t.Fatal(err)
	}
	want := map[int64]statistics.IndexerUse{1: {Queries: 6, Results: 16}, 2: {Queries: 4}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("usage = %v, want %v", got, want)
	}
	later, err := rollup.IndexerUsage(t.Context(), now.AddDate(0, 0, 1))
	if err != nil || later[1].Queries != 4 {
		t.Errorf("a day later = %v, %v; the oldest day of the window has left it", later, err)
	}
}
