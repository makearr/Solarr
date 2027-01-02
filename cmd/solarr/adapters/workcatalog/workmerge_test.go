package workcatalog_test

import (
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/makearr/Solarr/cmd/solarr/adapters/adaptertest"
	"github.com/makearr/Solarr/cmd/solarr/adapters/workcatalog"
	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/statistics"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/storetest"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/migrations"
)

func newStatistics(t *testing.T) *store.Store {
	t.Helper()
	opened, err := storetest.Open(t, clock.NewFakeAtEpoch(), store.Config{
		Name: "statistics", Path: filepath.Join(t.TempDir(), "statistics.db"), Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = opened.Close() })
	owner, err := migrations.Statistics()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(t.Context(), opened, t.TempDir(), owner); err != nil {
		t.Fatal(err)
	}
	return opened
}

// A request naming a work an earlier pair of it merged away means the work that took it over.
func TestWorkMerger_SettlesAChainAndKeepsOthersApart(t *testing.T) {
	opened := adaptertest.NewLibrary(t)
	identity := library.NewIdentity(opened)
	add := func(externalID string) int64 {
		result, err := library.NewSeries(opened).Upsert(t.Context(), clock.NewFakeAtEpoch().Now(), library.SeriesWrite{
			Work: library.WorkIdentity{MediaType: "tv", CanonicalTitle: "Lantern Bay", SortTitle: "Lantern Bay"},
			IDs:  []library.ExternalIDWrite{{Provider: "tvdb", ExternalID: externalID}},
		})
		if err != nil {
			t.Fatal(err)
		}
		return result.WorkID
	}
	first, second, third, other := add("one"), add("two"), add("three"), add("four")
	registry, err := media.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	merger := workcatalog.WorkMerger{Identity: identity, History: statistics.NewHistory(newStatistics(t)), Registry: registry, Logger: slog.New(slog.DiscardHandler)}

	done, failed, err := merger.Settle(t.Context(), []apiserver.WorkPair{
		{WorkID: second, IntoWorkID: first}, {WorkID: third, IntoWorkID: second}, {WorkID: other + 100, IntoWorkID: first},
	}, false)
	if err != nil || done != 2 || failed != 1 {
		t.Fatalf("Settle = %d, %d, %v; want 2 merged and the missing one failed", done, failed, err)
	}
	merges, err := identity.MergesInto(t.Context(), first)
	if err != nil || len(merges) != 2 {
		t.Fatalf("MergesInto = %+v, %v; want both, each undoable", merges, err)
	}

	if done, failed, err := merger.Settle(t.Context(), []apiserver.WorkPair{{WorkID: other, IntoWorkID: first}}, true); err != nil || done != 1 || failed != 0 {
		t.Fatalf("Settle apart = %d, %d, %v", done, failed, err)
	}
	if refused, err := identity.MergeRefused(t.Context(), first, other); err != nil || !refused {
		t.Errorf("MergeRefused = %t, %v", refused, err)
	}
}

// A merge made by hand is logged like any other, so the kept work's page offers to undo it.
func TestWorkMerger_AMergeByHandCanBeUndone(t *testing.T) {
	opened := adaptertest.NewLibrary(t)
	identity := library.NewIdentity(opened)
	add := func(externalID string) int64 {
		result, err := library.NewSeries(opened).Upsert(t.Context(), clock.NewFakeAtEpoch().Now(), library.SeriesWrite{
			Work: library.WorkIdentity{MediaType: "tv", CanonicalTitle: "Lantern " + externalID, SortTitle: "Lantern"},
			IDs:  []library.ExternalIDWrite{{Provider: "tvdb", ExternalID: externalID}},
		})
		if err != nil {
			t.Fatal(err)
		}
		return result.WorkID
	}
	keep, drop := add("one"), add("two")
	registry, err := media.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	merger := workcatalog.WorkMerger{Identity: identity, History: statistics.NewHistory(newStatistics(t)), Registry: registry, Logger: slog.New(slog.DiscardHandler)}
	if _, err := merger.Merge(t.Context(), drop, keep, false); err != nil {
		t.Fatalf("Merge: %v", err)
	}
	entries, err := merger.Absorbed(t.Context(), keep)
	if err != nil || len(entries) != 1 || entries[0].WorkId != drop {
		t.Fatalf("Absorbed = %+v, %v", entries, err)
	}
	if err := merger.Undo(t.Context(), keep, entries[0].Id); err != nil {
		t.Fatalf("Undo: %v", err)
	}
	if mediaType, err := identity.WorkMediaType(t.Context(), drop); err != nil || mediaType != "tv" {
		t.Errorf("the merged work did not come back: %q, %v", mediaType, err)
	}
}
