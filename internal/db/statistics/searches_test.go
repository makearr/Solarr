package statistics_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/statistics"
)

// Searches are counted per library since a time with how many found something; retention removes the old ones.
func TestCandidates_SearchesAreCountedPerLibraryAndRetired(t *testing.T) {
	candidates := statistics.NewCandidates(openStatistics(t))
	ctx := t.Context()
	for _, s := range []struct {
		category int64
		found    bool
		at       int64
	}{{1, false, 100}, {1, true, 2_000}, {1, false, 3_000}, {2, true, 3_000}} {
		if err := candidates.RecordSearch(ctx, s.category, 9, s.found, time.Unix(s.at, 0)); err != nil {
			t.Fatal(err)
		}
	}
	got, err := candidates.SearchesByCategory(ctx, 1_000)
	if err != nil {
		t.Fatal(err)
	}
	figure := func(category int64, key string, n int64) statistics.Figure {
		return statistics.Figure{Metric: library.StatSearches, Dimension: statistics.Dimension(category, key), Value: float64(n), Count: n}
	}
	want := []statistics.Figure{
		figure(1, library.SearchesKeySearched, 2), figure(1, library.SearchesKeyFound, 1),
		figure(2, library.SearchesKeySearched, 1), figure(2, library.SearchesKeyFound, 1),
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("searches = %+v, want %+v", got, want)
	}
	retired, err := candidates.Retire(ctx, time.Unix(5_000, 0), time.Unix(2_500, 0), 10)
	if err != nil || retired.Searches != 2 {
		t.Fatalf("retired %+v, %v; want the two searches before 2500", retired, err)
	}
	if left, _ := candidates.SearchesByCategory(ctx, 0); len(left) != 4 || left[0].Count != 1 {
		t.Errorf("after retention %+v, want one search left in each library", left)
	}
}

// History is counted per library, indexer and kind since a time; removals and rows without an indexer are left out.
func TestCandidates_HistoryByIndexer(t *testing.T) {
	opened := openStatistics(t)
	history, candidates := statistics.NewHistory(opened), statistics.NewCandidates(opened)
	ctx := t.Context()
	for _, e := range []statistics.HistoryEntry{
		{At: 2_000, Kind: "download.grabbed", CategoryID: 1, Indexer: "geek"},
		{At: 2_100, Kind: "download.grabbed", CategoryID: 1, Indexer: "geek"},
		{At: 2_200, Kind: "download.failed", CategoryID: 1, Indexer: "geek"},
		{At: 2_300, Kind: "download.removed", CategoryID: 1, Indexer: "geek"},
		{At: 2_400, Kind: "download.imported", CategoryID: 1},
		{At: 100, Kind: "download.grabbed", CategoryID: 1, Indexer: "geek"},
	} {
		if _, err := history.Append(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	got, err := candidates.HistoryByIndexer(ctx, 1_000)
	if err != nil {
		t.Fatal(err)
	}
	figure := func(key string, n int64) statistics.Figure {
		return statistics.Figure{Metric: library.StatIndexers, Dimension: statistics.Dimension(1, key), Value: float64(n), Count: n}
	}
	want := []statistics.Figure{figure("geek|failed", 1), figure("geek|grabbed", 2)}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("history by indexer = %+v, want %+v", got, want)
	}
}

// One work's history pages newest first by id, whatever other works wrote between.
func TestHistory_ListsOneWorkOrAll(t *testing.T) {
	history := statistics.NewHistory(openStatistics(t))
	var ids []int64
	for index, work := range []int64{1, 2, 1, 1} {
		id, err := history.Append(t.Context(), statistics.HistoryEntry{At: int64(1_000 - index), Kind: "download.grabbed", WorkID: work})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	for _, want := range []struct {
		work, before int64
		limit        int
		ids          []int64
	}{
		{0, 0, 10, []int64{ids[3], ids[2], ids[1], ids[0]}},
		{1, 0, 2, []int64{ids[3], ids[2]}},
		{1, ids[2], 2, []int64{ids[0]}},
	} {
		entries, err := history.List(t.Context(), want.work, want.before, want.limit)
		if err != nil {
			t.Fatal(err)
		}
		var got []int64
		for _, entry := range entries {
			got = append(got, entry.ID)
		}
		if !reflect.DeepEqual(got, want.ids) {
			t.Errorf("work %d before %d = %v, want %v", want.work, want.before, got, want.ids)
		}
	}

	failed, err := history.Append(t.Context(), statistics.HistoryEntry{At: 2_000, Kind: "download.failed", WorkID: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := history.Append(t.Context(), statistics.HistoryEntry{At: 2_001, Kind: "download.grabbed", WorkID: 1}); err != nil {
		t.Fatal(err)
	}
	outcomes, err := history.Outcomes(t.Context(), 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(outcomes) != 1 || outcomes[0].ID != failed {
		t.Errorf("outcomes = %v, want the failure %d and not the later grab", outcomes, failed)
	}
}
