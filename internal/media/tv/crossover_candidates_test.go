package tv_test

import (
	"context"
	"fmt"
	"log/slog"
	"reflect"
	"strconv"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/tv"
	"github.com/makearr/Solarr/internal/metadata/skyhook"
	"github.com/makearr/Solarr/internal/metadata/tvdb"
	"github.com/makearr/Solarr/internal/metadata/tvmaze"
	"github.com/makearr/Solarr/internal/metadata/wikidata"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// seriesByID answers Skyhook with a series per TheTVDB id.
type seriesByID map[int64]skyhook.Series

func (s seriesByID) Series(_ context.Context, id int64) (skyhook.Series, error) { return s[id], nil }
func (s seriesByID) Search(context.Context, string) ([]skyhook.Series, error) {
	return nil, nil
}

// episodeListsByID answers the pass with a series per TheTVDB id, as the providers list it.
type episodeListsByID map[int64]tv.Series

func (e episodeListsByID) EpisodeList(_ context.Context, ids tv.IDs) (tv.Series, error) {
	return e[ids.TVDB], nil
}

func eventSeries(id int64, title string, episodes ...skyhook.Episode) skyhook.Series {
	return skyhook.Series{TVDBID: id, Title: title, FirstAired: "2018-01-01", Status: "Continuing", Episodes: episodes}
}

func eventEpisode(id int64, season, number int, title, date string) skyhook.Episode {
	return skyhook.Episode{TVDBID: id, SeasonNumber: season, EpisodeNumber: number, Title: title, AirDate: date}
}

func listOf(title string, episodes ...tv.Episode) tv.Series {
	return tv.Series{Title: title, Episodes: episodes}
}

func TestTheFranchisePassFindsACrossoverInProviderListsAndJoinsTheSeriesItTouches(t *testing.T) {
	sky := seriesByID{
		11: eventSeries(11, "Invented Show", eventEpisode(111, 1, 5, "Great Night (1)", "2018-12-09")),
		22: eventSeries(22, "Invented Spinoff", eventEpisode(222, 1, 8, "Great Night (3)", "2018-12-11")),
	}
	service, opened := newService(t, sky, fakeTVmaze{err: tvmaze.ErrNotFound})
	for _, id := range []int64{11, 22} {
		if _, err := service.Add(t.Context(), tv.AddRequest{IDs: tv.IDs{TVDB: id}, CategoryID: 7, ProfileID: 1, Monitor: tv.MonitorNone}); err != nil {
			t.Fatal(err)
		}
	}
	// Wikidata puts each held series in a franchise of its own with the sequel the library lacks.
	source := fakeFranchises{
		ties: map[wikidata.SeriesRef]wikidata.SeriesTies{
			{TVDB: 11}: {Franchises: []wikidata.Franchise{{QID: "Q100", Label: "Show Family", Named: true}}},
			{TVDB: 22}: {Franchises: []wikidata.Franchise{{QID: "Q200", Label: "Spinoff Family", Named: true}}},
		},
		members: map[string][]wikidata.FranchiseSeries{
			"Q100": {{QID: "Q1", Label: "Invented Show", TVDB: 11}, {QID: "Q3", Label: "Invented Sequel", TVDB: 33}},
			"Q200": {{QID: "Q2", Label: "Invented Spinoff", TVDB: 22}, {QID: "Q3", Label: "Invented Sequel", TVDB: 33}},
		},
	}
	lists := episodeListsByID{
		11: listOf("Invented Show", tv.Episode{Season: 1, Number: 5, Title: "Great Night (1)", AirDate: "2018-12-09"}),
		22: listOf("Invented Spinoff", tv.Episode{Season: 1, Number: 8, Title: "Great Night (3)", AirDate: "2018-12-11"}),
		33: listOf("Invented Sequel", tv.Episode{Season: 2, Number: 3, Title: "Great Night (2)", AirDate: "2018-12-10"}),
	}
	franchises, crossovers := library.NewFranchises(opened), library.NewCrossovers(opened)
	pass := tv.FranchisePass{
		Source: source, Franchises: franchises, Crossovers: crossovers, Series: service.Series, Episodes: lists, Clock: clock.NewFakeAtEpoch(),
		Logger: slog.New(slog.DiscardHandler),
	}
	if err := pass.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatal(err)
	}

	events, err := crossovers.List(t.Context(), "tv")
	if err != nil || len(events) != 1 {
		t.Fatalf("events = %+v, %v; want the one event both families found, merged", events, err)
	}
	event := events[0]
	if event.Name != "Great Night" || event.Total != 3 || len(event.Members) != 2 || len(event.Missing) != 1 || event.Missing[0].Number != 2 ||
		event.Missing[0].ExternalID != "33" || event.Missing[0].WorkID != 0 || event.Gaps != nil {
		t.Errorf("event = %+v; want Great Night, 3 parts, two held and part 2 an episode of the sequel the library lacks", event)
	}

	collections, err := franchises.InCategory(t.Context(), "tv", 7)
	if err != nil {
		t.Fatal(err)
	}
	var joined library.FranchiseRow
	for _, collection := range collections {
		if len(collection.Members) == 2 {
			joined = collection
		}
	}
	if joined.ID == 0 {
		t.Fatalf("collections = %+v; want the two series that share the event in one collection", collections)
	}

	// Taking one out sticks: the next pass does not put it back, though the event is still there.
	if err := franchises.Dismiss(t.Context(), joined.ID, joined.Members[1].WorkID); err != nil {
		t.Fatal(err)
	}
	if err := pass.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatal(err)
	}
	if collections, err = franchises.InCategory(t.Context(), "tv", 7); err != nil {
		t.Fatal(err)
	}
	for _, collection := range collections {
		if len(collection.Members) > 1 {
			t.Errorf("collection %q holds %d series again after one was taken out", collection.Name, len(collection.Members))
		}
	}
}

// fakeSeriesLists answers TheTVDB's lists by series and the entries of each list, and counts what was asked.
type fakeSeriesLists struct {
	lists   map[int64][]tvdb.List
	entries map[int64][]tvdb.ListEntry
	asked   []string
}

func (f *fakeSeriesLists) SeriesLists(_ context.Context, id int64) ([]tvdb.List, error) {
	f.asked = append(f.asked, "series:"+strconv.FormatInt(id, 10))
	return f.lists[id], nil
}

func (f *fakeSeriesLists) ListEntries(_ context.Context, id int64) ([]tvdb.ListEntry, error) {
	f.asked = append(f.asked, "list:"+strconv.FormatInt(id, 10))
	return f.entries[id], nil
}

func TestTheFranchisePassComparesTheSeriesOfAnOfficialListOnlyAndAsksEachSeriesAMonth(t *testing.T) {
	sky := seriesByID{
		11: eventSeries(11, "Invented Show", eventEpisode(111, 1, 5, "Great Night (1)", "2018-12-09")),
		22: eventSeries(22, "Invented Spinoff", eventEpisode(222, 1, 8, "Quiet Night", "2018-12-11")),
	}
	service, opened := newService(t, sky, fakeTVmaze{err: tvmaze.ErrNotFound})
	for _, id := range []int64{11, 22} {
		if _, err := service.Add(t.Context(), tv.AddRequest{IDs: tv.IDs{TVDB: id}, CategoryID: 7, ProfileID: 1, Monitor: tv.MonitorNone}); err != nil {
			t.Fatal(err)
		}
	}
	lists := &fakeSeriesLists{
		lists: map[int64][]tvdb.List{
			11: {{ID: 500, Name: "Invented Franchise", IsOfficial: true}, {ID: 600, Name: "Someone's favourites"}},
			22: {{ID: 500, Name: "Invented Franchise", IsOfficial: true}},
		},
		entries: map[int64][]tvdb.ListEntry{
			500: {{SeriesID: 11, Order: 1}, {SeriesID: 22, Order: 2}, {SeriesID: 33, Order: 3}, {MovieID: 900, Order: 4}},
			600: {{SeriesID: 11}, {SeriesID: 44}},
		},
	}
	episodes := episodeListsByID{
		11: listOf("Invented Show", tv.Episode{Season: 1, Number: 5, Title: "Great Night (1)", AirDate: "2018-12-09"}),
		22: listOf("Invented Spinoff", tv.Episode{Season: 1, Number: 8, Title: "Quiet Night", AirDate: "2018-12-11"}),
		33: listOf("Invented Sequel", tv.Episode{Season: 2, Number: 3, Title: "Great Night (2)", AirDate: "2018-12-10"}),
		44: listOf("Unrelated Show", tv.Episode{Season: 1, Number: 1, Title: "Great Night (3)", AirDate: "2018-12-12"}),
	}
	crossovers := library.NewCrossovers(opened)
	pass := tv.FranchisePass{
		Franchises: library.NewFranchises(opened), Crossovers: crossovers, Series: service.Series, Episodes: episodes, Lists: lists,
		Clock: clock.NewFakeAtEpoch(), Logger: slog.New(slog.DiscardHandler),
	}
	if err := pass.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"series:11", "list:500", "series:22"}; !reflect.DeepEqual(lists.asked, want) {
		t.Errorf("asked %v, want %v: a user's list is not read, an official one once", lists.asked, want)
	}
	events, err := crossovers.List(t.Context(), "tv")
	if err != nil || len(events) != 1 {
		t.Fatalf("events = %+v, %v; want the one the official list's series share", events, err)
	}
	if event := events[0]; event.Name != "Great Night" || event.Total != 2 || len(event.Missing) != 1 || event.Missing[0].ExternalID != "33" {
		t.Errorf("event = %+v; want Great Night in two parts, part 2 the sequel's, and nothing of the user's list", event)
	}

	lists.asked = nil
	if err := pass.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatal(err)
	}
	if len(lists.asked) != 0 {
		t.Errorf("asked again within the month: %v", lists.asked)
	}
}

// failingLists answers some series with an error instead of a list.
type failingLists struct {
	episodeListsByID
	errs map[int64]error
}

func (f failingLists) EpisodeList(ctx context.Context, ids tv.IDs) (tv.Series, error) {
	if err := f.errs[ids.TVDB]; err != nil {
		return tv.Series{}, err
	}
	return f.episodeListsByID.EpisodeList(ctx, ids)
}

func TestTheFranchisePassReadsListsAgainWhoseSeriesCouldNotAllBeCompared(t *testing.T) {
	for name, test := range map[string]struct {
		err   error
		again bool
	}{
		"a source is down":        {fmt.Errorf("%w: %w", tv.ErrNoSource, media.ErrSourceUnavailable), true},
		"no source knows the one": {tv.ErrNoSource, false},
	} {
		service, opened := newService(t, seriesByID{11: eventSeries(11, "Invented Show")}, fakeTVmaze{err: tvmaze.ErrNotFound})
		if _, err := service.Add(t.Context(), tv.AddRequest{IDs: tv.IDs{TVDB: 11}, CategoryID: 7, ProfileID: 1, Monitor: tv.MonitorNone}); err != nil {
			t.Fatal(err)
		}
		lists := &fakeSeriesLists{
			lists:   map[int64][]tvdb.List{11: {{ID: 500, Name: "Invented Franchise", IsOfficial: true}}},
			entries: map[int64][]tvdb.ListEntry{500: {{SeriesID: 11, Order: 1}, {SeriesID: 33, Order: 2}}},
		}
		episodes := failingLists{episodeListsByID{11: listOf("Invented Show")}, map[int64]error{33: test.err}}
		for range 2 {
			lists.asked = nil
			pass := tv.FranchisePass{
				Franchises: library.NewFranchises(opened), Crossovers: library.NewCrossovers(opened), Series: service.Series, Episodes: episodes, Lists: lists,
				Clock: clock.NewFake(addNow), Logger: slog.New(slog.DiscardHandler),
			}
			if err := pass.Run(t.Context(), jobs.Job{}); err != nil {
				t.Fatal(err)
			}
		}
		if again := len(lists.asked) > 0; again != test.again {
			t.Errorf("%s: the second pass read the lists = %v (%v), want %v", name, again, lists.asked, test.again)
		}
	}
}
