package tv_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/db/store/storetest"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/tv"
	"github.com/makearr/Solarr/internal/mediaserver"
	"github.com/makearr/Solarr/internal/metadata/fanart"
	"github.com/makearr/Solarr/internal/metadata/kitsu"
	"github.com/makearr/Solarr/internal/metadata/omdb"
	"github.com/makearr/Solarr/internal/metadata/skyhook"
	"github.com/makearr/Solarr/internal/metadata/specprovider"
	"github.com/makearr/Solarr/internal/metadata/tmdb"
	"github.com/makearr/Solarr/internal/metadata/tvmaze"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/httpx"
	"github.com/makearr/Solarr/migrations"
)

func newLibrary(t *testing.T) *store.Store {
	t.Helper()
	directory := t.TempDir()
	backups := filepath.Join(directory, "backups")
	if err := os.MkdirAll(backups, 0o755); err != nil {
		t.Fatal(err)
	}
	// The library's own clock decides which episodes are out, so it reads the hour the tests add at.
	opened, err := storetest.Open(t, clock.NewFake(addNow), store.Config{
		Name: "library", Path: filepath.Join(directory, "library.db"), Logger: slog.New(slog.DiscardHandler),
	})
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
	return opened
}

type fakeSkyhook struct {
	series skyhook.Series
	err    error
}

func (f fakeSkyhook) Series(context.Context, int64) (skyhook.Series, error) { return f.series, f.err }
func (f fakeSkyhook) Search(context.Context, string) ([]skyhook.Series, error) {
	return []skyhook.Series{f.series}, f.err
}

type fakeTVmaze struct {
	show     tvmaze.Show
	episodes []tvmaze.Episode
	err      error
}

func (f fakeTVmaze) Show(context.Context, int64) (tvmaze.Show, error)       { return f.show, f.err }
func (f fakeTVmaze) LookupTVDB(context.Context, int64) (tvmaze.Show, error) { return f.show, f.err }
func (f fakeTVmaze) Episodes(context.Context, int64) ([]tvmaze.Episode, error) {
	return f.episodes, f.err
}
func (f fakeTVmaze) Aliases(context.Context, int64) ([]string, error) {
	return []string{"Alt Name"}, f.err
}
func (f fakeTVmaze) Cast(context.Context, int64) ([]tvmaze.CastMember, error) {
	return nil, f.err
}

var addNow = time.Date(2026, 10, 2, 12, 0, 0, 0, time.UTC)

func newService(t *testing.T, sky tv.SeriesSource, maze fakeTVmaze) (tv.Service, *store.Store) {
	t.Helper()
	opened := newLibrary(t)
	fake := clock.NewFakeAtEpoch()
	fake.Set(addNow)
	return tv.Service{
		Skyhook: sky, TVmaze: maze, Series: library.NewSeries(opened), Exclusions: library.NewExclusions(opened), Desired: library.NewDesired(opened), Clock: fake,
	}, opened
}

// A show that aired two seasons (the second still has its last two episodes to come) plus a recap special.
func fixtureSkyhook() skyhook.Series {
	episode := func(id int64, season, number int, date string) skyhook.Episode {
		return skyhook.Episode{TVDBID: id, SeasonNumber: season, EpisodeNumber: number, Title: "Episode", AirDate: date}
	}
	return skyhook.Series{
		TVDBID: 1234, TVMazeID: 42, Title: "Example Show", FirstAired: "2025-01-05", Status: "Continuing",
		Episodes: []skyhook.Episode{
			episode(1, 0, 1, "2024-12-30"),
			episode(2, 1, 1, "2025-01-05"), episode(3, 1, 2, "2025-01-12"),
			episode(4, 2, 1, "2026-09-20"), episode(5, 2, 2, "2026-10-05"), episode(6, 2, 3, "2026-10-12"),
		},
	}
}

func partMonitoring(t *testing.T, opened *store.Store, workID int64) map[string]int64 {
	t.Helper()
	parts, err := librarydb.New(opened.Read()).ListWorkParts(t.Context(), workID)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]int64{}
	for _, part := range parts {
		out[part.MediaRef] = part.Monitored
	}
	return out
}

func TestAddStoresTheSeriesWithASeasonItemEach(t *testing.T) {
	service, opened := newService(t, fakeSkyhook{series: fixtureSkyhook()}, fakeTVmaze{show: tvmaze.Show{ID: 42, Name: "Example Show"}})
	result, err := service.Add(t.Context(), tv.AddRequest{IDs: tv.IDs{TVDB: 1234}, CategoryID: 7, ProfileID: 3, Monitor: tv.MonitorAll})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Created || result.Episodes != 6 || result.Seasons != 3 {
		t.Fatalf("result = %+v", result)
	}
	items, err := librarydb.New(opened.Read()).ListDesiredItemsForWork(t.Context(), result.WorkID)
	if err != nil || len(items) != 3 {
		t.Fatalf("items = %d, %v", len(items), err)
	}
	byRef := map[string]librarydb.DesiredItem{}
	for _, item := range items {
		byRef[item.MediaRef] = item
	}
	// Season 2 owes only the episode that has aired; the two still to come are not missing.
	if byRef["s01"].RequiredCount.Int64 != 2 || byRef["s02"].RequiredCount.Int64 != 1 || byRef["s00"].Monitored != 0 {
		t.Errorf("seasons = %+v", byRef)
	}
	if byRef["s01"].CategoryID != 7 || byRef["s01"].SatisfactionKind != "SET" {
		t.Errorf("season item = %+v", byRef["s01"])
	}
}

func TestMonitorOptionsChooseTheStartingEpisodes(t *testing.T) {
	cases := map[tv.MonitorOption][]string{
		tv.MonitorAll:         {"s01:e01", "s01:e02", "s02:e01", "s02:e02", "s02:e03"},
		tv.MonitorFuture:      {"s02:e02", "s02:e03"},
		tv.MonitorRecent:      {"s02:e01", "s02:e02", "s02:e03"},
		tv.MonitorPilot:       {"s01:e01"},
		tv.MonitorFirstSeason: {"s01:e01", "s01:e02"},
		tv.MonitorLastSeason:  {"s02:e01", "s02:e02", "s02:e03"},
		tv.MonitorExisting:    nil,
		tv.MonitorNone:        nil,
	}
	for option, want := range cases {
		service, opened := newService(t, fakeSkyhook{series: fixtureSkyhook()}, fakeTVmaze{err: tvmaze.ErrNotFound})
		result, err := service.Add(t.Context(), tv.AddRequest{IDs: tv.IDs{TVDB: 1234}, Monitor: option})
		if err != nil {
			t.Fatalf("%s: %v", option, err)
		}
		got := partMonitoring(t, opened, result.WorkID)
		for ref, monitored := range got {
			expected := false
			for _, ref2 := range want {
				if ref == ref2 {
					expected = true
				}
			}
			if (monitored == 1) != expected {
				t.Errorf("%s: %s monitored=%d, want %v", option, ref, monitored, expected)
			}
		}
		if got["s00:e01"] != 0 {
			t.Errorf("%s: specials stay unmonitored unless asked for", option)
		}
	}
}

func TestSpecialsAreMonitoredOnlyWhenAskedFor(t *testing.T) {
	service, opened := newService(t, fakeSkyhook{series: fixtureSkyhook()}, fakeTVmaze{err: tvmaze.ErrNotFound})
	result, err := service.Add(t.Context(), tv.AddRequest{IDs: tv.IDs{TVDB: 1234}, Monitor: tv.MonitorAll, Specials: true})
	if err != nil {
		t.Fatal(err)
	}
	if partMonitoring(t, opened, result.WorkID)["s00:e01"] != 1 {
		t.Error("the special should be monitored")
	}
}

func TestAddingAgainRefreshesWithoutChangingMonitoring(t *testing.T) {
	service, opened := newService(t, fakeSkyhook{series: fixtureSkyhook()}, fakeTVmaze{err: tvmaze.ErrNotFound})
	first, err := service.Add(t.Context(), tv.AddRequest{IDs: tv.IDs{TVDB: 1234}, Monitor: tv.MonitorAll, CategoryID: 1, ProfileID: 1})
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.Add(t.Context(), tv.AddRequest{IDs: tv.IDs{TVDB: 1234}, Monitor: tv.MonitorNone, CategoryID: 1, ProfileID: 1})
	if err != nil {
		t.Fatal(err)
	}
	if second.Created || second.WorkID != first.WorkID {
		t.Fatalf("second = %+v", second)
	}
	if partMonitoring(t, opened, first.WorkID)["s01:e01"] != 1 {
		t.Error("re-adding with a different monitor option must not unmonitor what is monitored")
	}
}

func TestFetchSurvivesOneSourceFailingButNotBoth(t *testing.T) {
	service, _ := newService(t, fakeSkyhook{err: errors.New("proxy down")}, fakeTVmaze{
		show:     tvmaze.Show{ID: 42, Name: "Example Show", Status: "Running"},
		episodes: []tvmaze.Episode{{ID: 9, Name: "Pilot", Season: 1, Number: new(int), Type: "regular"}},
	})
	*service.TVmaze.(fakeTVmaze).episodes[0].Number = 1
	series, err := service.Fetch(t.Context(), tv.IDs{TVDB: 1234})
	if err != nil || series.Title != "Example Show" || len(series.Episodes) != 1 {
		t.Fatalf("series = %+v, %v", series, err)
	}

	both, _ := newService(t, fakeSkyhook{err: errors.New("down")}, fakeTVmaze{err: tvmaze.ErrNotFound})
	if _, err := both.Fetch(t.Context(), tv.IDs{TVDB: 1234}); !errors.Is(err, tv.ErrNoSource) {
		t.Errorf("err = %v, want ErrNoSource", err)
	}
}

func TestATVmazeIDThatNamesAnotherTVDBSeriesIsDropped(t *testing.T) {
	other := int64(272090)
	sky := fixtureSkyhook()
	service, _ := newService(t, fakeSkyhook{series: sky}, fakeTVmaze{show: tvmaze.Show{ID: 42, Name: "The Older Show", Externals: tvmaze.Externals{TheTVDB: &other}}})
	series, err := service.Fetch(t.Context(), tv.IDs{TVDB: 1234})
	if err != nil || series.IDs.TVmaze != 0 {
		t.Fatalf("tvmaze id = %d, %v: the show TVmaze lists under another TheTVDB id is not this series", series.IDs.TVmaze, err)
	}
}

func TestSearchAnswersCandidatesUpToTheLimit(t *testing.T) {
	sky := skyhook.Series{TVDBID: 5, Title: "Alpha", FirstAired: "2019-04-01", Network: "Net", Status: "Ended",
		Images: []skyhook.Image{{CoverType: "Banner", URL: "b"}, {CoverType: "Poster", URL: "p"}}}
	service, _ := newService(t, fakeSkyhook{series: sky}, fakeTVmaze{})
	got, err := service.Search(t.Context(), "alpha", 0, 5)
	if err != nil || len(got) != 1 || got[0].Year != 2019 || got[0].Poster != "p" || got[0].Status != tv.StatusEnded {
		t.Errorf("candidates = %+v, %v", got, err)
	}
}

func TestRefreshMonitorsNewEpisodesByTheirSeasonAndNewSeasonsWhenTheSeriesIsWanted(t *testing.T) {
	sky := fixtureSkyhook()
	service, opened := newService(t, searchSkyhook{series: sky}, fakeTVmaze{err: tvmaze.ErrNotFound})
	service.Reader = library.NewSeriesReader(opened)
	added, err := service.Add(t.Context(), tv.AddRequest{IDs: tv.IDs{TVDB: 1234}, CategoryID: 3, ProfileID: 1, Monitor: tv.MonitorFirstSeason})
	if err != nil {
		t.Fatal(err)
	}
	pinProfile(t, opened, added.WorkID, 1)

	grown := fixtureSkyhook()
	extra := func(id int64, season, number int, date string) skyhook.Episode {
		return skyhook.Episode{TVDBID: id, SeasonNumber: season, EpisodeNumber: number, Title: "New", AirDate: date}
	}
	grown.Episodes = append(grown.Episodes, extra(7, 1, 3, "2025-01-19"), extra(8, 2, 4, "2026-10-19"), extra(9, 3, 1, "2026-11-01"), extra(10, 0, 2, "2026-10-01"))
	service.Skyhook = searchSkyhook{series: grown}
	if _, err := service.Refresh(t.Context(), tv.RefreshRequest{WorkID: added.WorkID, CategoryID: 3, ProfileID: 1}); err != nil {
		t.Fatal(err)
	}

	detail, err := library.NewSeriesReader(opened).GetOf(t.Context(), tv.MediaType, 3, added.WorkID, addNow)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, episode := range detail.Episodes {
		got[tv.MediaRef(episode.Season, episode.Number)] = episode.Monitored
	}
	want := map[string]bool{"s01:e03": true, "s02:e04": false, "s03:e01": true, "s00:e02": false, "s02:e01": false, "s01:e01": true}
	for ref, monitored := range want {
		if got[ref] != monitored {
			t.Errorf("%s monitored = %v, want %v", ref, got[ref], monitored)
		}
	}
	if len(detail.Episodes) != 10 {
		t.Errorf("episodes = %d, want the original six and the four new ones", len(detail.Episodes))
	}
}

func TestRefreshLeavesANewSeasonUnmonitoredWhenTheLibraryDoesNotMonitorNewSeasons(t *testing.T) {
	service, opened := newService(t, searchSkyhook{series: fixtureSkyhook()}, fakeTVmaze{err: tvmaze.ErrNotFound})
	service.Reader = library.NewSeriesReader(opened)
	service.MonitorNewSeasons = func(categoryID int64) bool { return categoryID != 3 }
	added, err := service.Add(t.Context(), tv.AddRequest{IDs: tv.IDs{TVDB: 1234}, CategoryID: 3, ProfileID: 1, Monitor: tv.MonitorFirstSeason})
	if err != nil {
		t.Fatal(err)
	}
	pinProfile(t, opened, added.WorkID, 1)
	grown := fixtureSkyhook()
	grown.Episodes = append(grown.Episodes, skyhook.Episode{TVDBID: 9, SeasonNumber: 3, EpisodeNumber: 1, Title: "New", AirDate: "2026-11-01"})
	service.Skyhook = searchSkyhook{series: grown}
	if _, err := service.Refresh(t.Context(), tv.RefreshRequest{WorkID: added.WorkID, CategoryID: 3, ProfileID: 1}); err != nil {
		t.Fatal(err)
	}
	if got := partMonitoring(t, opened, added.WorkID)["s03:e01"]; got != 0 {
		t.Errorf("the new season's episode monitored = %d, want 0", got)
	}
}

func TestRefreshRemovesAnEpisodeSkyhookNoLongerListsWhenNothingHoldsOnToIt(t *testing.T) {
	service, opened := newService(t, searchSkyhook{series: fixtureSkyhook()}, fakeTVmaze{err: tvmaze.ErrNotFound})
	service.Reader = library.NewSeriesReader(opened)
	added, err := service.Add(t.Context(), tv.AddRequest{IDs: tv.IDs{TVDB: 1234}, CategoryID: 3, ProfileID: 1, Monitor: tv.MonitorAll})
	if err != nil {
		t.Fatal(err)
	}
	pinProfile(t, opened, added.WorkID, 1)
	shrunk := fixtureSkyhook()
	shrunk.Episodes = shrunk.Episodes[:len(shrunk.Episodes)-1]
	service.Skyhook = searchSkyhook{series: shrunk}
	refreshed, err := service.Refresh(t.Context(), tv.RefreshRequest{WorkID: added.WorkID, CategoryID: 3, ProfileID: 1})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(refreshed.Pruned, []string{"s02:e03"}) {
		t.Errorf("pruned = %v, want the episode the list lost", refreshed.Pruned)
	}
	if _, stillThere := partMonitoring(t, opened, added.WorkID)["s02:e03"]; stillThere {
		t.Error("the removed episode is still stored")
	}
}

func TestRefreshMarksAHeldEpisodeSkyhookNoLongerListsAsRemovedUpstream(t *testing.T) {
	service, opened := newService(t, searchSkyhook{series: fixtureSkyhook()}, fakeTVmaze{err: tvmaze.ErrNotFound})
	service.Reader = library.NewSeriesReader(opened)
	added, err := service.Add(t.Context(), tv.AddRequest{IDs: tv.IDs{TVDB: 1234}, CategoryID: 3, ProfileID: 1, Monitor: tv.MonitorAll})
	if err != nil {
		t.Fatal(err)
	}
	pinProfile(t, opened, added.WorkID, 1)
	registered, err := library.NewPhysical(opened).RegisterBatch(t.Context(), 1, []library.PhysicalFile{{RelPath: "Example Show/Season 02/e03.mkv", SizeBytes: 1, QuickHash: "held", FirstSeenAt: time.Unix(1, 0)}})
	if err != nil {
		t.Fatal(err)
	}
	links := []library.SeriesFileLink{{MediaObjectID: registered[0].MediaObjectID, Parts: []library.PartKey{{MediaRef: tv.MediaRef(2, 3)}}}}
	if _, err := library.NewSeries(opened).AttachFiles(t.Context(), addNow, added.WorkID, 1, links); err != nil {
		t.Fatal(err)
	}
	shrunk := fixtureSkyhook()
	shrunk.Episodes = shrunk.Episodes[:len(shrunk.Episodes)-1]
	service.Skyhook = searchSkyhook{series: shrunk}
	refreshed, err := service.Refresh(t.Context(), tv.RefreshRequest{WorkID: added.WorkID, CategoryID: 3, ProfileID: 1})
	if err != nil {
		t.Fatal(err)
	}
	detail, err := service.Reader.GetOf(t.Context(), tv.MediaType, 3, added.WorkID, addNow)
	if err != nil {
		t.Fatal(err)
	}
	if len(refreshed.Pruned) != 0 || detail.Summary.Fields[tv.FieldRemovedUpstream] != "S02E03" {
		t.Errorf("pruned %v, removed_upstream %q; want the held episode kept and marked S02E03", refreshed.Pruned, detail.Summary.Fields[tv.FieldRemovedUpstream])
	}
	service.Skyhook = searchSkyhook{series: fixtureSkyhook()}
	if _, err := service.Refresh(t.Context(), tv.RefreshRequest{WorkID: added.WorkID, CategoryID: 3, ProfileID: 1}); err != nil {
		t.Fatal(err)
	}
	if detail, err = service.Reader.GetOf(t.Context(), tv.MediaType, 3, added.WorkID, addNow); err != nil || detail.Summary.Fields[tv.FieldRemovedUpstream] != "" {
		t.Errorf("listed again, the mark should go: %q, %v", detail.Summary.Fields[tv.FieldRemovedUpstream], err)
	}
}

func TestApplyMonitorReappliesSonarrsChoicesToAHeldSeries(t *testing.T) {
	service, opened := newService(t, searchSkyhook{series: fixtureSkyhook()}, fakeTVmaze{err: tvmaze.ErrNotFound})
	service.Reader = library.NewSeriesReader(opened)
	added, err := service.Add(t.Context(), tv.AddRequest{IDs: tv.IDs{TVDB: 1234}, CategoryID: 3, ProfileID: 1, Monitor: tv.MonitorAll})
	if err != nil {
		t.Fatal(err)
	}
	pinProfile(t, opened, added.WorkID, 1)
	monitored := func() (map[string]int64, map[string]bool) {
		parts := partMonitoring(t, opened, added.WorkID)
		seasons, err := service.Reader.SeasonMonitoring(t.Context(), added.WorkID)
		if err != nil {
			t.Fatal(err)
		}
		bySeason := map[string]bool{}
		for season, on := range seasons {
			bySeason[tv.SeasonRef(season)] = on
		}
		return parts, bySeason
	}

	if err := service.ApplyMonitor(t.Context(), 3, added.WorkID, tv.MonitorLastSeason, false); err != nil {
		t.Fatal(err)
	}
	parts, seasons := monitored()
	if parts["s01:e01"] != 0 || parts["s02:e01"] != 1 || parts["s02:e03"] != 1 || seasons["s01"] || !seasons["s02"] {
		t.Errorf("last season: parts = %v, seasons = %v", parts, seasons)
	}
	if err := service.ApplyMonitor(t.Context(), 3, added.WorkID, tv.MonitorNone, false); err != nil {
		t.Fatal(err)
	}
	parts, seasons = monitored()
	if parts["s02:e01"] != 0 || seasons["s02"] {
		t.Errorf("none: parts = %v, seasons = %v", parts, seasons)
	}
	if err := service.ApplyMonitor(t.Context(), 3, added.WorkID, "sometimes", false); err == nil {
		t.Error("an unknown option was accepted")
	}
}

func TestSetEpisodeMonitoringChangesOnlyTheEpisodesItNames(t *testing.T) {
	service, opened := newService(t, searchSkyhook{series: fixtureSkyhook()}, fakeTVmaze{err: tvmaze.ErrNotFound})
	service.Reader = library.NewSeriesReader(opened)
	added, err := service.Add(t.Context(), tv.AddRequest{IDs: tv.IDs{TVDB: 1234}, CategoryID: 3, ProfileID: 1, Monitor: tv.MonitorAll})
	if err != nil {
		t.Fatal(err)
	}
	pinProfile(t, opened, added.WorkID, 1)
	if err := service.SetEpisodeMonitoring(t.Context(), 3, added.WorkID, map[tv.Key]bool{{Season: 1, Number: 2}: false, {Season: 2, Number: 1}: true}); err != nil {
		t.Fatal(err)
	}
	parts := partMonitoring(t, opened, added.WorkID)
	if parts["s01:e01"] != 1 || parts["s01:e02"] != 0 || parts["s02:e01"] != 1 || parts["s02:e03"] != 1 {
		t.Errorf("parts = %v: the unnamed ones stay as the add left them", parts)
	}
}

// seriesIn answers the series a library holds, each as the TV reader sees it on addNow.
func seriesIn(ctx context.Context, opened *store.Store, categoryID int64) ([]library.SeriesSummary, error) {
	rows, err := library.NewWorks(opened).List(ctx, library.WorkFilter{MediaType: "tv", CategoryIDs: []int64{categoryID}}, library.WorkCursor{}, 50)
	if err != nil {
		return nil, err
	}
	summaries := make([]library.SeriesSummary, 0, len(rows))
	for _, row := range rows {
		detail, err := library.NewSeriesReader(opened).GetOf(ctx, tv.MediaType, categoryID, row.ID, addNow)
		if err != nil {
			return nil, err
		}
		summaries = append(summaries, detail.Summary)
	}
	return summaries, nil
}

func TestRefreshIsSkippedWhileSkyhookIsDownSoTheFallbacksNumbersNeverReachTheLibrary(t *testing.T) {
	service, opened := newService(t, searchSkyhook{series: fixtureSkyhook()}, fakeTVmaze{err: tvmaze.ErrNotFound})
	service.Reader = library.NewSeriesReader(opened)
	added, err := service.Add(t.Context(), tv.AddRequest{IDs: tv.IDs{TVDB: 1234}, CategoryID: 3, ProfileID: 1, Monitor: tv.MonitorAll})
	if err != nil {
		t.Fatal(err)
	}
	pinProfile(t, opened, added.WorkID, 1)
	before := partMonitoring(t, opened, added.WorkID)

	number := 9
	service.Skyhook = fakeSkyhook{err: errors.New("skyhook timed out")}
	service.TVmaze = fakeTVmaze{
		show:     tvmaze.Show{ID: 42, Name: "Example Show"},
		episodes: []tvmaze.Episode{{ID: 1, Name: "Other numbering", Season: 4, Number: &number, Airdate: "2025-01-05"}},
	}
	if _, err := service.Refresh(t.Context(), tv.RefreshRequest{WorkID: added.WorkID, CategoryID: 3, ProfileID: 1}); !errors.Is(err, media.ErrSourceUnavailable) {
		t.Fatalf("Refresh err = %v, want ErrSourceUnavailable", err)
	}
	if after := partMonitoring(t, opened, added.WorkID); !reflect.DeepEqual(after, before) {
		t.Errorf("parts = %v, want %v unchanged", after, before)
	}
}

func TestRefreshIsSkippedWhileASourceTheRecordWasBuiltFromDoesNotAnswer(t *testing.T) {
	for _, test := range []struct {
		name     string
		atAdd    fakeTVmaze
		wantSkip bool
	}{
		{"it contributed", fakeTVmaze{show: tvmaze.Show{ID: 42, Name: "Example Show"}}, true},
		{"it knew nothing", fakeTVmaze{err: tvmaze.ErrNotFound}, false},
	} {
		service, opened := newService(t, searchSkyhook{series: fixtureSkyhook()}, test.atAdd)
		service.Reader = library.NewSeriesReader(opened)
		added, err := service.Add(t.Context(), tv.AddRequest{IDs: tv.IDs{TVDB: 1234}, CategoryID: 3, ProfileID: 1, Monitor: tv.MonitorAll})
		if err != nil {
			t.Fatal(err)
		}
		service.TVmaze = fakeTVmaze{err: errors.New("tvmaze timed out")}
		_, err = service.Refresh(t.Context(), tv.RefreshRequest{WorkID: added.WorkID, CategoryID: 3, ProfileID: 1})
		if skipped := errors.Is(err, media.ErrSourceUnavailable); skipped != test.wantSkip {
			t.Errorf("%s: Refresh err = %v, skipped %v, want skipped %v", test.name, err, skipped, test.wantSkip)
		}
	}
}

type fakeOMDb struct {
	movie   omdb.Movie
	err     error
	seasons map[int]omdb.Season
}

func (fakeOMDb) Configured() bool                                    { return true }
func (f fakeOMDb) Movie(context.Context, string) (omdb.Movie, error) { return f.movie, f.err }
func (f fakeOMDb) Season(_ context.Context, _ string, number int) (omdb.Season, error) {
	season, found := f.seasons[number]
	if !found {
		return omdb.Season{}, omdb.ErrNotFound
	}
	return season, nil
}

type fakeFanart struct{ show fanart.Show }

func (fakeFanart) Configured() bool                                   { return true }
func (f fakeFanart) Show(context.Context, int64) (fanart.Show, error) { return f.show, nil }

func TestFetchTakesOMDbsRatingAndFanartsLogoWhereNoOneElseHasThem(t *testing.T) {
	service, _ := newService(t, fakeSkyhook{err: errors.New("proxy down")}, fakeTVmaze{show: tvmaze.Show{ID: 42, Name: "Example Show", Status: "Running"}})
	service.OMDb = fakeOMDb{movie: omdb.Movie{IMDbID: "tt9000009", Plot: "A longer plot.", IMDbRating: "8.4", IMDbVotes: "1,200"}}
	service.Fanart = fakeFanart{show: fanart.Show{Logos: []fanart.Image{{URL: "https://assets.example/logo.png", Lang: "en", Likes: "3"}}}}
	series, err := service.Fetch(t.Context(), tv.IDs{TVDB: 1234, IMDb: "tt9000009"})
	if err != nil {
		t.Fatal(err)
	}
	if series.Rating != 8.4 || series.RatingVotes != 1200 || series.Overview != "A longer plot." {
		t.Errorf("rating = %v/%d, overview = %q", series.Rating, series.RatingVotes, series.Overview)
	}
	want := []tv.Image{{Kind: "logo", URL: "https://assets.example/logo.png", Source: "fanart"}}
	if !reflect.DeepEqual(series.Images, want) {
		t.Errorf("images = %+v, want %+v", series.Images, want)
	}
}

func TestFetchTakesEpisodeRatingsFromOMDbSeasonListsWithoutAddingEpisodes(t *testing.T) {
	service, _ := newService(t, fakeSkyhook{err: errors.New("proxy down")}, fakeTVmaze{show: tvmaze.Show{ID: 42, Name: "Example Show", Status: "Running"}})
	service.OMDb = fakeOMDb{
		movie: omdb.Movie{IMDbID: "tt9000009", Seasons: "2", IMDbRating: "8.4"},
		seasons: map[int]omdb.Season{
			1: {Episodes: []omdb.Episode{{Episode: "1", IMDbRating: "8.1"}, {Episode: "2", IMDbRating: "N/A"}, {Episode: "3", IMDbRating: "11"}}},
			2: {Episodes: []omdb.Episode{{Episode: "1", IMDbRating: "9.0"}}},
		},
	}
	series, err := service.Fetch(t.Context(), tv.IDs{TVDB: 1234, IMDb: "tt9000009"})
	if err != nil {
		t.Fatal(err)
	}
	want := map[tv.Key]tv.EpisodeRating{{Season: 1, Number: 1}: {Score: 8.1}, {Season: 2, Number: 1}: {Score: 9.0}}
	if !reflect.DeepEqual(series.EpisodeRatings, want) {
		t.Errorf("ratings = %+v, want %+v", series.EpisodeRatings, want)
	}
}

type fakeKitsu struct{ anime kitsu.Anime }

func (f fakeKitsu) ByAniList(context.Context, int64) (kitsu.Anime, error) { return f.anime, nil }

func TestFetchFillsAnAnimesIDsAndRatingFromKitsu(t *testing.T) {
	service, _ := newService(t, fakeSkyhook{err: errors.New("proxy down")}, fakeTVmaze{show: tvmaze.Show{ID: 42, Name: "Example Show"}})
	service.Kitsu = fakeKitsu{anime: kitsu.Anime{Synopsis: "A story.", AverageRating: "80.5", UserCount: 900, StartDate: "2006-10-04",
		Mappings: map[string]string{"myanimelist/anime": "55", "anidb": "146"}}}
	series, err := service.Fetch(t.Context(), tv.IDs{TVDB: 1234, AniList: []int64{77}})
	if err != nil {
		t.Fatal(err)
	}
	if series.Rating != 8.05 || series.RatingVotes != 900 || series.Overview != "A story." || !reflect.DeepEqual(series.IDs.MAL, []int64{55}) || !reflect.DeepEqual(series.IDs.AniDB, []int64{146}) {
		t.Errorf("series = rating %v/%d, overview %q, ids %+v", series.Rating, series.RatingVotes, series.Overview, series.IDs)
	}
}

type fakeLocal struct {
	item  mediaserver.Item
	found bool
	asked []string
}

func (f *fakeLocal) Ask(_ context.Context, categoryID int64, kind, mediaType string, question mediaserver.Question) (mediaserver.Item, bool, error) {
	f.asked = append(f.asked, fmt.Sprintf("%d %s %s tvdb=%s", categoryID, kind, mediaType, question.IDs["tvdb"]))
	return f.item, f.found, nil
}

func (f *fakeLocal) AskByPath(_ context.Context, categoryID int64, path string) (mediaserver.Item, bool, error) {
	f.asked = append(f.asked, fmt.Sprintf("%d path %s", categoryID, path))
	return f.item, f.found, nil
}

func TestGuessByPathNamesAFolderByTheServersIDsAndOnlyForATVItem(t *testing.T) {
	service, _ := newService(t, fakeSkyhook{}, fakeTVmaze{})
	service.Local = &fakeLocal{found: true, item: mediaserver.Item{MediaType: "tv", IDs: map[string]string{"tvdb": "1234", "tmdb": "5", "imdb": "tt7"}}}
	if got, want := service.GuessByPath(t.Context(), 4, "/tv/Example Show"), (tv.FolderGuess{TVDBID: 1234, TMDBID: 5, IMDbID: "tt7"}); got != want {
		t.Errorf("guess = %+v, want %+v", got, want)
	}
	service.Local = &fakeLocal{found: true, item: mediaserver.Item{MediaType: "movie", IDs: map[string]string{"tvdb": "1234"}}}
	if got := service.GuessByPath(t.Context(), 4, "/tv/Example Show"); got != (tv.FolderGuess{}) {
		t.Errorf("a film answered a folder: %+v", got)
	}
	if got := service.GuessByPath(t.Context(), 0, "/tv/Example Show"); got != (tv.FolderGuess{}) {
		t.Errorf("a lookup with no library asked a server: %+v", got)
	}
}

func localOrder() []string {
	return []string{settings.TVSourceTVmaze, "local:jellyfin"}
}

func TestFetchForRanksAMediaServerAfterEveryProviderAndKeepsItsOwnValueWhereNoneHasOne(t *testing.T) {
	service, _ := newService(t, fakeSkyhook{err: errors.New("proxy down")}, fakeTVmaze{show: tvmaze.Show{ID: 42, Name: "Example Show", Summary: "Outside words."}})
	local := &fakeLocal{found: true, item: mediaserver.Item{Title: "Home Name", Overview: "Home words.", AgeRating: "TV-14",
		IDs: map[string]string{"tvdb": "1234", "tmdb": "55"}, Genres: []string{"Drama"}}}
	service.Local = local
	service.PriorityFor = func(int64) []string { return localOrder() }
	series, err := service.FetchFor(t.Context(), 7, tv.IDs{TVDB: 1234})
	if err != nil {
		t.Fatal(err)
	}
	if series.Title != "Example Show" || series.Overview != "Outside words." || series.ContentRating != "TV-14" || !reflect.DeepEqual(series.Genres, []string{"Drama"}) || series.IDs.TMDB != 55 {
		t.Errorf("series = %q / %q / %q / %v / tmdb %d", series.Title, series.Overview, series.ContentRating, series.Genres, series.IDs.TMDB)
	}
	if want := []string{"7 jellyfin tv tvdb=1234"}; !reflect.DeepEqual(local.asked, want) {
		t.Errorf("asked = %q, want %q", local.asked, want)
	}
}

func TestFetchForKeepsTheFileIDWhereTheMediaServerDisagrees(t *testing.T) {
	service, _ := newService(t, fakeSkyhook{err: errors.New("proxy down")}, fakeTVmaze{show: tvmaze.Show{ID: 42, Name: "Example Show"}})
	service.Local = &fakeLocal{found: true, item: mediaserver.Item{IDs: map[string]string{"tvdb": "9999", "imdb": "tt1"}}}
	service.PriorityFor = func(int64) []string { return localOrder() }
	series, err := service.FetchFor(t.Context(), 7, tv.IDs{TVDB: 1234})
	if err != nil {
		t.Fatal(err)
	}
	if series.IDs.TVDB == 9999 || series.IDs.IMDb != "tt1" {
		t.Errorf("tvdb = %d, imdb = %q: the server's tvdb must not replace the file's, its imdb fills the gap", series.IDs.TVDB, series.IDs.IMDb)
	}
}

func TestFetchForAsksNoMediaServerWithoutALibrary(t *testing.T) {
	service, _ := newService(t, fakeSkyhook{err: errors.New("proxy down")}, fakeTVmaze{show: tvmaze.Show{ID: 42, Name: "Example Show"}})
	local := &fakeLocal{found: true, item: mediaserver.Item{Title: "Home Name"}}
	service.Local = local
	service.Priority = localOrder
	if _, err := service.Fetch(t.Context(), tv.IDs{TVDB: 1234}); err != nil {
		t.Fatal(err)
	}
	if len(local.asked) != 0 {
		t.Errorf("asked = %q, want none", local.asked)
	}
}

type fakeDataset struct{}

func (fakeDataset) Rating(context.Context, string) (float64, int64, error) { return 7.4, 3100, nil }

func TestFetchFillsASeriesRatingFromTheIMDbDatasetWhereNoOtherHoldsOne(t *testing.T) {
	service, _ := newService(t, fakeSkyhook{err: errors.New("proxy down")}, fakeTVmaze{show: tvmaze.Show{ID: 42, Name: "Example Show"}})
	service.IMDb = fakeDataset{}
	service.Priority = func() []string { return []string{settings.TVSourceTVmaze, settings.MovieSourceIMDb} }
	series, err := service.Fetch(t.Context(), tv.IDs{TVDB: 1234, IMDb: "tt0000001"})
	if err != nil {
		t.Fatal(err)
	}
	if series.Rating != 7.4 || series.RatingVotes != 3100 {
		t.Errorf("rating = %v/%d, want 7.4/3100 from the dataset", series.Rating, series.RatingVotes)
	}
}

type fakeRecords struct{ record specprovider.Record }

func (f fakeRecords) ByID(_ context.Context, namespace, id string) (specprovider.Record, error) {
	if namespace == "imdb" && id == "tt9000009" {
		return f.record, nil
	}
	return specprovider.Record{}, errors.New("not found")
}

func TestFetchMergesADefinitionsSeriesFieldsAndNeverItsEpisodes(t *testing.T) {
	service, _ := newService(t, fakeSkyhook{err: errors.New("proxy down")}, fakeTVmaze{show: tvmaze.Show{ID: 42, Name: "Example Show", Status: "Running"}})
	service.Records = func(key string) tv.RecordProvider {
		if key != "def:mine" {
			return nil
		}
		return fakeRecords{record: specprovider.Record{
			Title: "Example Show", Overview: "From the definition.", Genres: []string{"Drama"},
			Parts: []specprovider.Part{{Title: "Ghost episode"}},
		}}
	}
	service.PriorityFor = func(int64) []string { return []string{"def:mine", settings.TVSourceTVmaze} }
	series, err := service.FetchFor(t.Context(), 1, tv.IDs{TVDB: 1234, IMDb: "tt9000009"})
	if err != nil {
		t.Fatal(err)
	}
	if series.Overview != "From the definition." {
		t.Errorf("overview = %q, want the definition's (first in the order)", series.Overview)
	}
	for _, episode := range series.Episodes {
		if episode.Title == "Ghost episode" {
			t.Fatal("a definition's parts must never become episodes")
		}
	}
}

func TestFetchFillsAnimeRegistryIDsFromTheIDMapWhereNoneIsKnown(t *testing.T) {
	service, _ := newService(t, fakeSkyhook{err: errors.New("proxy down")}, fakeTVmaze{show: tvmaze.Show{ID: 42, Name: "Example Show"}})
	service.AnimeIDs = func(_ context.Context, tvdb int64) (anidb, mal, anilist []int64) {
		if tvdb != 1234 {
			return nil, nil, nil
		}
		return []int64{10}, []int64{30}, []int64{20}
	}
	series, err := service.FetchFor(t.Context(), 1, tv.IDs{TVDB: 1234, AniList: []int64{77}})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(series.IDs.AniDB, []int64{10}) || !reflect.DeepEqual(series.IDs.MAL, []int64{30}) || !reflect.DeepEqual(series.IDs.AniList, []int64{77}) {
		t.Errorf("ids = %+v, want the map's AniDB and MAL and the AniList id already held", series.IDs)
	}
}

// Every source that answers an outage, not just "no such series", is named in Failed so a refresh is not built on fewer sources.
func TestFetchNamesAnOMDbAndFanartOutageInFailedButNotTheirNotFound(t *testing.T) {
	for name, test := range map[string]struct {
		omdbErr, fanartErr error
		want               []string
	}{
		"outage":    {errors.New("omdb timed out"), errors.New("fanart timed out"), []string{"omdb", "fanart"}},
		"not found": {omdb.ErrNotFound, fanart.ErrNotFound, nil},
		"refused":   {&httpx.StatusError{Status: 400, Class: httpx.ClassTerminal}, &httpx.StatusError{Status: 404, Class: httpx.ClassTerminal}, nil},
		"throttled": {&httpx.StatusError{Status: 429, Class: httpx.ClassRetryable}, &httpx.StatusError{Status: 503, Class: httpx.ClassRetryable}, []string{"omdb", "fanart"}},
	} {
		service, _ := newService(t, fakeSkyhook{err: errors.New("proxy down")}, fakeTVmaze{show: tvmaze.Show{ID: 42, Name: "Example Show", Status: "Running"}})
		service.OMDb = fakeOMDb{err: test.omdbErr}
		service.Fanart = failingFanart{err: test.fanartErr}
		series, err := service.Fetch(t.Context(), tv.IDs{TVDB: 1234, IMDb: "tt9000009"})
		if err != nil {
			t.Fatal(err)
		}
		failed := slices.DeleteFunc(slices.Clone(series.Failed), func(source string) bool { return source == "skyhook" })
		slices.Sort(failed)
		want := slices.Clone(test.want)
		slices.Sort(want)
		if !slices.Equal(failed, want) {
			t.Errorf("%s: failed = %v, want %v", name, failed, want)
		}
	}
}

type failingFanart struct{ err error }

func (failingFanart) Configured() bool { return true }
func (f failingFanart) Show(context.Context, int64) (fanart.Show, error) {
	return fanart.Show{}, f.err
}

// A refusal of the one request (a language the proxy does not serve, a 400) is not an outage: the refresh goes on with the other sources.
func TestFetchCountsSkyhookAsFailedOnlyForAnOutageNotARefusal(t *testing.T) {
	for name, test := range map[string]struct {
		err  error
		want bool
	}{
		"refused":  {&httpx.StatusError{Status: 400, Class: httpx.ClassTerminal}, false},
		"down":     {&httpx.StatusError{Status: 503, Class: httpx.ClassRetryable}, true},
		"timeout":  {errors.New("dial: i/o timeout"), true},
		"no match": {skyhook.ErrNotFound, false},
	} {
		service, _ := newService(t, fakeSkyhook{err: test.err}, fakeTVmaze{show: tvmaze.Show{ID: 42, Name: "Example Show", Status: "Running"}})
		series, err := service.Fetch(t.Context(), tv.IDs{TVDB: 1234})
		if err != nil {
			t.Fatal(err)
		}
		if got := slices.Contains(series.Failed, "skyhook"); got != test.want {
			t.Errorf("%s: skyhook failed = %v, want %v (failed %v)", name, got, test.want, series.Failed)
		}
	}
}

// skyhookRemovingTheWork removes the series while the providers are being asked, as a revert does under a running refresh.
type skyhookRemovingTheWork struct {
	fakeSkyhook
	remove func()
}

func (f skyhookRemovingTheWork) Series(ctx context.Context, id int64) (skyhook.Series, error) {
	f.remove()
	return f.fakeSkyhook.Series(ctx, id)
}

func TestRefreshOfASeriesRemovedMeanwhileStoresNothing(t *testing.T) {
	service, opened := newService(t, fakeSkyhook{series: fixtureSkyhook()}, fakeTVmaze{err: tvmaze.ErrNotFound})
	service.Reader = library.NewSeriesReader(opened)
	added, err := service.Add(t.Context(), tv.AddRequest{IDs: tv.IDs{TVDB: 1234}, Monitor: tv.MonitorAll, CategoryID: 1, ProfileID: 1})
	if err != nil {
		t.Fatal(err)
	}
	service.Skyhook = skyhookRemovingTheWork{fakeSkyhook: fakeSkyhook{series: fixtureSkyhook()}, remove: func() {
		if _, err := opened.WriteDB().ExecContext(t.Context(), `DELETE FROM work WHERE id = ?`, added.WorkID); err != nil {
			t.Error(err)
		}
	}}
	if _, err := service.Refresh(t.Context(), tv.RefreshRequest{WorkID: added.WorkID, CategoryID: 1, ProfileID: 1, Force: true}); err != nil {
		t.Fatalf("refresh of a removed series: %v, want it to end quietly", err)
	}
	var works int
	if err := opened.WriteDB().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM work`).Scan(&works); err != nil || works != 0 {
		t.Errorf("works after the refresh = %d (%v), want 0", works, err)
	}
}

// countedOMDb records which seasons were asked for; the ones in failing answer with an outage.
type countedOMDb struct {
	fakeOMDb
	failing int
	asked   *[]int
}

func (c countedOMDb) Season(ctx context.Context, id string, number int) (omdb.Season, error) {
	*c.asked = append(*c.asked, number)
	if number == c.failing {
		return omdb.Season{}, errors.New("request limit reached")
	}
	return c.fakeOMDb.Season(ctx, id, number)
}

func TestOMDbIsAskedForNoMoreSeasonsOnceItRefuses(t *testing.T) {
	var asked []int
	service, _ := newService(t, fakeSkyhook{series: fixtureSkyhook()}, fakeTVmaze{err: tvmaze.ErrNotFound})
	service.OMDb = countedOMDb{fakeOMDb{movie: omdb.Movie{IMDbID: "tt9000009", Seasons: "5"}}, 3, &asked}
	if _, err := service.Fetch(t.Context(), tv.IDs{TVDB: 1234, IMDb: "tt9000009"}); err != nil {
		t.Fatal(err)
	}
	if want := []int{1, 2, 3}; !slices.Equal(asked, want) {
		t.Errorf("seasons asked = %v, want %v: a missing one is passed over, a refusal ends it", asked, want)
	}
}

func TestAnEpisodeListAsksOnlyTheSourcesThatListEpisodes(t *testing.T) {
	var asked []int
	service, _ := newService(t, fakeSkyhook{series: fixtureSkyhook()}, fakeTVmaze{err: tvmaze.ErrNotFound})
	shows := map[int64]bool{}
	service.TMDB = askedTMDB{fakeTMDB{series: sampleTMDB(), seasons: []tmdb.Season{sampleTMDBSeason()}}, &shows}
	service.OMDb = countedOMDb{fakeOMDb{movie: omdb.Movie{Seasons: "5"}}, 0, &asked}
	series, err := service.EpisodeList(t.Context(), tv.IDs{TVDB: 1234, IMDb: "tt9000009"})
	if err != nil || len(series.Episodes) != 6 || len(asked) != 0 || len(shows) != 0 {
		t.Errorf("episodes = %d, %v, OMDb seasons asked %v, TMDB shows asked %v; want Skyhook's six and nothing asked", len(series.Episodes), err, asked, shows)
	}
	if series, err = service.EpisodeList(t.Context(), tv.IDs{TMDB: 7}); err != nil || len(series.Episodes) == 0 || !shows[7] {
		t.Errorf("episodes = %d, %v; want TMDB's for a series TheTVDB does not have", len(series.Episodes), err)
	}
}

func TestASeriesNoSourceCouldAnswerForSaysSoWhenOneIsDown(t *testing.T) {
	for name, test := range map[string]struct {
		sky  error
		down bool
	}{"down": {errors.New("proxy down"), true}, "unknown": {skyhook.ErrNotFound, false}} {
		service, _ := newService(t, fakeSkyhook{err: test.sky}, fakeTVmaze{err: tvmaze.ErrNotFound})
		_, err := service.Fetch(t.Context(), tv.IDs{TVDB: 1234})
		if !errors.Is(err, tv.ErrNoSource) || errors.Is(err, media.ErrSourceUnavailable) != test.down {
			t.Errorf("%s: err = %v; want ErrNoSource, unavailable = %v", name, err, test.down)
		}
	}
}

// movedMaze lost the show Skyhook names and has the series under a new id; its episodes may not be readable.
type movedMaze struct {
	fakeTVmaze
	episodesErr error
}

func (movedMaze) Show(context.Context, int64) (tvmaze.Show, error) {
	return tvmaze.Show{}, tvmaze.ErrNotFound
}
func (m movedMaze) Episodes(context.Context, int64) ([]tvmaze.Episode, error) {
	return nil, m.episodesErr
}

func TestAShowTVmazeMovedIsFoundByItsTVDBIDAndAnUnreadEpisodeListIsAnOutage(t *testing.T) {
	maze := fakeTVmaze{show: tvmaze.Show{ID: 77, Name: "Example Show"}}
	service, _ := newService(t, fakeSkyhook{series: fixtureSkyhook()}, maze)
	for name, test := range map[string]struct {
		err  error
		want []string
	}{"read": {nil, nil}, "unread": {errors.New("timed out"), []string{"tvmaze"}}} {
		service.TVmaze = movedMaze{maze, test.err}
		series, err := service.Fetch(t.Context(), tv.IDs{TVDB: 1234, TVmaze: 42})
		if err != nil || series.IDs.TVmaze != 77 || !slices.Equal(series.Failed, test.want) {
			t.Errorf("%s: tvmaze id = %d, failed = %v, %v; want 77 and %v", name, series.IDs.TVmaze, series.Failed, err, test.want)
		}
	}
}

// lostTMDB cannot look a series up by another provider's id.
type lostTMDB struct {
	fakeTMDB
	err error
}

func (l lostTMDB) FindByTVDB(context.Context, int64) (tmdb.Hit, error) { return tmdb.Hit{}, l.err }

func TestAFailedTMDBLookupIsAnOutageAndAnUnknownSeriesIsNot(t *testing.T) {
	for name, test := range map[string]struct {
		err  error
		want []string
	}{"outage": {errors.New("timed out"), []string{"tmdb"}}, "unknown": {tmdb.ErrNotFound, nil}} {
		service, _ := newService(t, fakeSkyhook{series: fixtureSkyhook()}, fakeTVmaze{err: tvmaze.ErrNotFound})
		service.TMDB = lostTMDB{err: test.err}
		series, err := service.Fetch(t.Context(), tv.IDs{TVDB: 1234})
		if err != nil || !slices.Equal(series.Failed, test.want) {
			t.Errorf("%s: failed = %v, %v; want %v", name, series.Failed, err, test.want)
		}
	}
}
