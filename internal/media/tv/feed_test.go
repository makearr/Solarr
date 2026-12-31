package tv_test

import (
	"context"
	"log/slog"
	"reflect"
	"sort"
	"testing"

	"github.com/makearr/Solarr/internal/acquiring/dispatch"
	"github.com/makearr/Solarr/internal/acquiring/indexer"
	"github.com/makearr/Solarr/internal/acquiring/judge"
	"github.com/makearr/Solarr/internal/acquiring/rss"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/statistics"
	"github.com/makearr/Solarr/internal/db/statistics/statisticstest"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media/tv"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/metadata/tvmaze"
)

// Sonarr's RSS Sync: a release in an indexer's feed that names a series of the library is judged against that
// series' wanted seasons without any search, and recorded as found by RSS. Another show's release is not, and a
// release of a season that wants nothing records nothing.
func TestFeed_OffersAReleaseToTheWantedSeasonOfTheSeriesItNames(t *testing.T) {
	cache := settingsCache(t)
	service, opened := newService(t, fakeSkyhook{series: fixtureSkyhook()}, fakeTVmaze{err: tvmaze.ErrNotFound})
	added, err := service.Add(t.Context(), tv.AddRequest{IDs: tv.IDs{TVDB: 1234}, CategoryID: 7, ProfileID: profileID(t, cache, "WEB 1080p"), Monitor: tv.MonitorAll})
	if err != nil {
		t.Fatal(err)
	}
	pinProfile(t, opened, added.WorkID, profileID(t, cache, "WEB 1080p"))
	desired := library.NewDesired(opened)
	items, err := desired.AlbumItemsForWork(t.Context(), added.WorkID)
	if err != nil {
		t.Fatal(err)
	}
	seasonItem := map[string]int64{}
	for _, item := range items {
		seasonItem[item.MediaRef] = item.ID
	}

	raw := func(title, guid string) indexer.RawItem {
		return indexer.RawItem{Title: title, GUID: guid, Link: "https://example.test/" + guid, SizeBytes: 2e9}
	}
	feed := &fakeIndexer{byFunction: map[string][]indexer.RawItem{"tvsearch": {
		raw("Example.Show.S01E01.1080p.WEB-DL.DDP5.1.H.264-GRP", "wanted"),
		raw("Other.Show.S01E01.1080p.WEB-DL.DDP5.1.H.264-GRP", "other-show"),
		raw("Example.Show.S09E01.1080p.WEB-DL.DDP5.1.H.264-GRP", "no-such-season"),
	}}}
	candidates := statistics.NewCandidates(statisticstest.Open(t))
	search := tv.Search{
		Series: library.NewSeriesReader(opened),
		Deps:   works.Deps{Desired: desired, Candidates: candidates, Settings: cache, Clock: clockAt(addNow)},
	}
	noClient := func(context.Context) ([]dispatch.DownloaderConn, error) { return nil, nil }
	grab := tv.Grab{Search: search, Dispatch: dispatch.Dispatch{
		Candidates: candidates, Acquisitions: library.NewAcquisitions(opened), Desired: desired, Downloaders: noClient,
	}}
	source := tv.Feed{
		Grab: grab, Reader: library.NewSeriesReader(opened), Logger: slog.New(slog.DiscardHandler),
		Indexers: func(context.Context) ([]judge.Conn, error) {
			return []judge.Conn{{ID: 1, Name: "Feed", Impl: "newznab", Client: feed}}, nil
		},
		Libraries: func() []int64 { return []int64{7} },
	}
	job := rss.NewJob(rss.Config{
		Sources: func() []rss.Source { return []rss.Source{{Name: "tv", Feed: source}} },
		Clock:   clockAt(addNow), Logger: slog.New(slog.DiscardHandler),
	})
	// The season still says UPGRADABLE although its episodes are missing: what fills a gap is never held (B3).
	if err := desired.SetAlbumState(t.Context(), seasonItem["s01"], tv.ItemStateUpgradable, 2); err != nil {
		t.Fatal(err)
	}
	if err := job.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	wantRequest := indexer.SearchRequest{Function: "tvsearch", Categories: []int{5000}, Limit: 100}
	if len(feed.requests) != 1 || !reflect.DeepEqual(feed.requests[0], wantRequest) {
		t.Errorf("feed requests = %+v, want one %+v", feed.requests, wantRequest)
	}
	recorded := map[string][]string{}
	for ref, itemID := range seasonItem {
		decisions, err := candidates.ListDecisionsForItem(t.Context(), itemID, 10)
		if err != nil {
			t.Fatal(err)
		}
		for _, decision := range decisions {
			recorded[ref] = append(recorded[ref], decision.ReleaseCandidate.GUID+" by "+decision.ReleaseCandidate.Source)
			if decision.Decision.Outcome != "ACCEPT" {
				t.Errorf("%s: %s %s", decision.ReleaseCandidate.GUID, decision.Decision.Outcome, decision.Decision.RejectionsJSON)
			}
		}
		sort.Strings(recorded[ref])
	}
	if want := map[string][]string{"s01": {"wanted by rss"}}; !reflect.DeepEqual(recorded, want) {
		t.Errorf("decisions recorded per season = %v, want %v", recorded, want)
	}
}

// A release named after series A is offered to series B's wanted season when A's episode is the same broadcast as B's,
// numbered as B numbers it, though A itself wants nothing (T23).
func TestFeed_OffersAReleaseOfTheSameBroadcastToTheOtherSeriesInItsOwnNumbering(t *testing.T) {
	cache := settingsCache(t)
	other := fixtureSkyhook()
	other.TVDBID, other.TVMazeID, other.Title = 5678, 43, "Other Show"
	service, opened := newService(t, twoSkyhook{1234: fixtureSkyhook(), 5678: other}, fakeTVmaze{err: tvmaze.ErrNotFound})
	profile := profileID(t, cache, "WEB 1080p")
	unwanted, err := service.Add(t.Context(), tv.AddRequest{IDs: tv.IDs{TVDB: 1234}, CategoryID: 7, ProfileID: profile, Monitor: tv.MonitorNone})
	if err != nil {
		t.Fatal(err)
	}
	wanting, err := service.Add(t.Context(), tv.AddRequest{IDs: tv.IDs{TVDB: 5678}, CategoryID: 7, ProfileID: profile, Monitor: tv.MonitorAll})
	if err != nil {
		t.Fatal(err)
	}
	pinProfile(t, opened, wanting.WorkID, profile)
	series := library.NewSeries(opened)
	partOf := func(workID int64, season, episode int) int64 {
		t.Helper()
		parts, _, err := series.ResolveParts(t.Context(), workID, []library.PartKey{{MediaRef: tv.MediaRef(season, episode)}})
		if err != nil || len(parts) != 1 {
			t.Fatalf("part %d:%d of %d: %v, %v", season, episode, workID, parts, err)
		}
		return parts[0].PartID
	}
	crossovers := library.NewCrossovers(opened)
	// The unwanted series numbers it season 1 episode 1, the wanting one season 2 episode 1.
	if err := crossovers.LinkSameContent(t.Context(), partOf(unwanted.WorkID, 1, 1), partOf(wanting.WorkID, 2, 1)); err != nil {
		t.Fatal(err)
	}
	desired := library.NewDesired(opened)
	items, err := desired.AlbumItemsForWork(t.Context(), wanting.WorkID)
	if err != nil {
		t.Fatal(err)
	}
	seasonItem := map[string]int64{}
	for _, item := range items {
		seasonItem[item.MediaRef] = item.ID
	}

	raw := func(title, guid string) indexer.RawItem {
		return indexer.RawItem{Title: title, GUID: guid, Link: "https://example.test/" + guid, SizeBytes: 2e9}
	}
	feed := &fakeIndexer{byFunction: map[string][]indexer.RawItem{"tvsearch": {
		raw("Example.Show.S01E01.1080p.WEB-DL.DDP5.1.H.264-GRP", "linked"),
		raw("Example.Show.S01E02.1080p.WEB-DL.DDP5.1.H.264-GRP", "unlinked"),
	}}}
	candidates := statistics.NewCandidates(statisticstest.Open(t))
	search := tv.Search{
		Series: library.NewSeriesReader(opened), Broadcasts: crossovers.SameContentOf,
		Deps: works.Deps{Desired: desired, Candidates: candidates, Settings: cache, Clock: clockAt(addNow)},
	}
	noClient := func(context.Context) ([]dispatch.DownloaderConn, error) { return nil, nil }
	grab := tv.Grab{Search: search, Dispatch: dispatch.Dispatch{
		Candidates: candidates, Acquisitions: library.NewAcquisitions(opened), Desired: desired, Downloaders: noClient,
	}}
	for _, run := range []struct {
		name       string
		broadcasts func(context.Context) (map[int64][]int64, error)
	}{
		{"without links", nil},
		{"with links", func(context.Context) (map[int64][]int64, error) {
			return map[int64][]int64{unwanted.WorkID: {wanting.WorkID}, wanting.WorkID: {unwanted.WorkID}}, nil
		}},
	} {
		name, broadcasts := run.name, run.broadcasts
		source := tv.Feed{
			Grab: grab, Reader: library.NewSeriesReader(opened), Logger: slog.New(slog.DiscardHandler), Broadcasts: broadcasts,
			Indexers: func(context.Context) ([]judge.Conn, error) {
				return []judge.Conn{{ID: 1, Name: "Feed", Impl: "newznab", Client: feed}}, nil
			},
			Libraries: func() []int64 { return []int64{7} },
		}
		job := rss.NewJob(rss.Config{
			Sources: func() []rss.Source { return []rss.Source{{Name: "tv", Feed: source}} },
			Clock:   clockAt(addNow), Logger: slog.New(slog.DiscardHandler),
		})
		if err := job.Run(t.Context(), jobs.Job{}); err != nil {
			t.Fatalf("%s: Run: %v", name, err)
		}
		recorded := map[string][]string{}
		for ref, itemID := range seasonItem {
			decisions, err := candidates.ListDecisionsForItem(t.Context(), itemID, 10)
			if err != nil {
				t.Fatal(err)
			}
			for _, decision := range decisions {
				recorded[ref] = append(recorded[ref], decision.ReleaseCandidate.GUID)
			}
		}
		want := map[string][]string{}
		if name == "with links" {
			want = map[string][]string{"s02": {"linked"}}
		}
		if !reflect.DeepEqual(recorded, want) {
			t.Errorf("%s: decisions recorded per season = %v, want %v", name, recorded, want)
		}
	}
}
