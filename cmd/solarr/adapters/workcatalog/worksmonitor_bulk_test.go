package workcatalog_test

import (
	"fmt"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/makearr/Solarr/cmd/solarr/adapters/adaptertest"
	"github.com/makearr/Solarr/cmd/solarr/adapters/settingsview"
	"github.com/makearr/Solarr/cmd/solarr/adapters/workcatalog"
	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// An Undo sends back only what a bulk monitor changed, so works already in the wanted state must not be listed.
func TestBulkSetMonitored_ListsOnlyTheWorksWhoseStateChanged(t *testing.T) {
	cache := adaptertest.NewSettings(t)
	opened := adaptertest.NewLibrary(t)
	category, err := cache.CreateCategory(t.Context(), "music", "Music", 0)
	if err != nil {
		t.Fatal(err)
	}
	identity, desired := library.NewIdentity(opened), library.NewDesired(opened)
	now := time.Unix(1_700_000_000, 0)
	var ids []int64
	for index, name := range []string{"already-monitored", "unmonitored", "second-unmonitored"} {
		resolved, err := identity.ResolveWorks(t.Context(), now, []library.WorkLink{{
			Provider: "musicbrainz:release-group", ExternalID: name, Confidence: 1,
			Work: library.WorkIdentity{MediaType: "music", CanonicalTitle: name, SortTitle: name},
		}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := desired.EnsureAlbumItem(t.Context(), library.AlbumRequest{
			WorkID: resolved[0], CategoryID: category.ID, ProfileID: 1, Monitored: index == 0,
		}); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, resolved[0])
	}
	list := workcatalog.Works{Works: library.NewWorks(opened), Clock: clock.NewFakeAtEpoch()}
	monitor := workcatalog.WorksMonitor{
		List: list, Works: library.NewWorks(opened), Desired: desired, Categories: settingsview.Categories{Cache: cache},
		DefaultProfileID: 1, Logger: slog.New(slog.DiscardHandler),
	}
	selection := apiserver.BulkSelection{WorksFilter: apiserver.WorksFilter{CategoryIDs: []int64{category.ID}}, IDs: ids}

	for _, step := range []struct {
		monitored bool
		preview   bool
		want      apiserver.BulkMonitorOutcome
	}{
		{true, true, apiserver.BulkMonitorOutcome{Matched: 3}},
		{true, false, apiserver.BulkMonitorOutcome{Matched: 3, Changed: []int64{ids[1], ids[2]}}},
		{true, false, apiserver.BulkMonitorOutcome{Matched: 3, Changed: []int64{}}},
		{false, false, apiserver.BulkMonitorOutcome{Matched: 3, Changed: ids}},
	} {
		got, err := monitor.BulkSetMonitored(t.Context(), selection, step.monitored, step.preview)
		if err != nil {
			t.Fatal(err)
		}
		if got.Matched != step.want.Matched || !slices.Equal(got.Changed, step.want.Changed) {
			t.Errorf("monitored=%v preview=%v: got %+v, want %+v", step.monitored, step.preview, got, step.want)
		}
	}

	// A stopped operation starts no further work.
	running := jobs.NewRunning(clock.NewFakeAtEpoch())
	ctx, operation := running.Begin(t.Context(), "x", 0)
	running.Stop(running.Snapshot()[0].JobID, 0)
	got, err := monitor.BulkSetMonitored(ctx, selection, true, false)
	if err != nil || got.Matched != 0 || !operation.Stopped() || running.Snapshot()[0].Total != 3 {
		t.Errorf("stopped monitor = %+v, %v, total %d", got, err, running.Snapshot()[0].Total)
	}
	edit := workcatalog.WorkEdit{Monitor: monitor}
	ctx, _ = running.Begin(t.Context(), "y", 0)
	running.Stop(-2, 0)
	if affected, err := edit.BulkEdit(ctx, selection, apiserver.BulkEditChange{}, false); err != nil || affected != 0 {
		t.Errorf("stopped edit = %d, %v", affected, err)
	}
}

// A selection made under a filter reaches exactly the rows the list showed under it, page after page.
func TestMatchingWorkIDs_IsWhatTheListShowsUnderTheSameFilter(t *testing.T) {
	cache := adaptertest.NewSettings(t)
	opened := adaptertest.NewLibrary(t)
	category, err := cache.CreateCategory(t.Context(), "music", "Music", 0)
	if err != nil {
		t.Fatal(err)
	}
	identity, desired := library.NewIdentity(opened), library.NewDesired(opened)
	var monitored, unmonitored []int64
	for index := range 450 {
		name := fmt.Sprintf("%c album %03d", 'a'+index%26, index)
		resolved, err := identity.ResolveWorks(t.Context(), time.Unix(1_700_000_000, 0), []library.WorkLink{{
			Provider: "musicbrainz:release-group", ExternalID: name, Confidence: 1,
			Work: library.WorkIdentity{MediaType: "music", CanonicalTitle: name, SortTitle: name},
		}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := desired.EnsureAlbumItem(t.Context(), library.AlbumRequest{
			WorkID: resolved[0], CategoryID: category.ID, ProfileID: 1, Monitored: index%2 == 0,
		}); err != nil {
			t.Fatal(err)
		}
		if index%2 == 0 {
			monitored = append(monitored, resolved[0])
		} else {
			unmonitored = append(unmonitored, resolved[0])
		}
	}
	list := workcatalog.Works{Works: library.NewWorks(opened), Clock: clock.NewFakeAtEpoch()}
	filter := apiserver.WorksFilter{CategoryIDs: []int64{category.ID}, RootFolderIDs: []int64{}, MediaTypes: []string{"music"}}
	for _, test := range []struct {
		name   string
		change func(*apiserver.BulkSelection)
		want   int
	}{
		{"everything", func(*apiserver.BulkSelection) {}, 450},
		{"a status", func(s *apiserver.BulkSelection) { s.Status = "unmonitored" }, len(unmonitored)},
		{"another type", func(s *apiserver.BulkSelection) { s.MediaTypes = []string{"tv"} }, 0},
		{"without one", func(s *apiserver.BulkSelection) { s.ExcludedIDs = monitored[:1] }, 449},
		{"named ones without one", func(s *apiserver.BulkSelection) { s.IDs, s.ExcludedIDs = monitored[:3], monitored[:1] }, 2},
		{"from a letter", func(s *apiserver.BulkSelection) { s.From = "y" }, 34},
		{"from a letter by artist, those without one last", func(s *apiserver.BulkSelection) { s.From, s.Sort = "y", apiserver.WorkSortArtist }, 450},
		{"an order that is not a name", func(s *apiserver.BulkSelection) { s.Sort = apiserver.WorkSortYear }, 450},
	} {
		selection := apiserver.BulkSelection{WorksFilter: filter}
		test.change(&selection)
		ids, err := list.MatchingWorkIDs(t.Context(), selection)
		if err != nil {
			t.Fatalf("%s: %v", test.name, err)
		}
		slices.Sort(ids)
		if len(ids) != test.want || len(slices.Compact(ids)) != test.want {
			t.Errorf("%s: %d works, want %d", test.name, len(ids), test.want)
		}
	}
}
