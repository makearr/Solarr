package tv

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/parsetv"
	"github.com/makearr/Solarr/internal/metadata/tvmaze"
	"github.com/makearr/Solarr/internal/platform/clock"
)

func storedEpisodes(series Series) []library.SeriesEpisode {
	var out []library.SeriesEpisode
	for _, episode := range series.Episodes {
		stored := library.SeriesEpisode{Season: episode.Season, Number: episode.Number, Title: episode.Title}
		for order, place := range episode.Orders {
			if stored.Orders == nil {
				stored.Orders = map[string]string{}
			}
			stored.Orders[order] = MediaRef(place.Season, place.Number)
		}
		out = append(out, stored)
	}
	return out
}

func readName(t *testing.T, series Series, name string) ([]library.PartKey, [][]Key) {
	t.Helper()
	info, ok := parsetv.ParsePath(name, clock.NewFakeAtEpoch().Now())
	if !ok {
		t.Fatalf("%q does not parse", name)
	}
	return newNumbering(storedEpisodes(series), clock.NewFakeAtEpoch().Now().AddDate(60, 0, 0)).read(info, name, 0)
}

// A source that numbers its own way is read without switching the series, and never outranks the series' own order.
func TestANumberUnderAnotherSourceResolves(t *testing.T) {
	aired := func(season, number int, date, title string) Episode {
		return Episode{Season: season, Number: number, AirDate: date, Title: title}
	}
	primary := Series{Sources: []string{sourceSkyhook}, Episodes: []Episode{
		aired(1, 1, "2020-01-01", "Arrival"), aired(1, 2, "2020-01-08", "Tide"), aired(2, 1, "2021-01-01", "Return"), aired(2, 2, "2021-01-08", "Ebb"),
	}}
	// One running season: the second season's first episode is its third.
	other := Series{Sources: []string{sourceTVmaze}, Episodes: []Episode{
		aired(1, 1, "2020-01-01", "Arrival"), aired(1, 2, "2020-01-08", "Tide"), aired(1, 3, "2021-01-01", "Return"),
	}}
	merged := Merge(primary, other)
	Service{}.addOrderNumbers(t.Context(), &merged)

	keys, rivals := readName(t, merged, "Harbor.Lights.S01E03.1080p.mkv")
	if want := []library.PartKey{{MediaRef: MediaRef(2, 1)}}; !reflect.DeepEqual(keys, want) || rivals != nil {
		t.Errorf("S01E03 = %+v, rivals %v; want %+v", keys, rivals, want)
	}
	if keys, rivals := readName(t, merged, "Harbor.Lights.S01E02.1080p.mkv"); len(keys) != 1 || keys[0].MediaRef != MediaRef(1, 2) || rivals != nil {
		t.Errorf("S01E02 = %+v, rivals %v", keys, rivals)
	}

	// TMDB files the first episode as a special, so S01E01 means two different episodes.
	addListedPlaces(&merged, sourceTMDB, []otherPlace{
		{Place: Key{0, 1}, Date: "2020-01-01", Title: "Arrival"}, {Place: Key{1, 1}, Date: "2020-01-08", Title: "Tide"},
		// The day alone does not say which episode this is.
		{Place: Key{1, 9}, Date: "2021-01-08", Title: "Something Else"},
	})
	Service{}.addOrderNumbers(t.Context(), &merged)
	if keys, rivals := readName(t, merged, "Harbor.Lights.S01E01.1080p.mkv"); !reflect.DeepEqual(keys, []library.PartKey{{MediaRef: MediaRef(1, 1)}}) || rivals != nil {
		t.Errorf("S01E01 = %+v, rivals %v; want the series' own", keys, rivals)
	}
	// Its title still proves the other order.
	if keys, _ := readName(t, merged, "Harbor.Lights.S01E01.Tide.1080p.mkv"); len(keys) != 1 || keys[0].MediaRef != MediaRef(1, 2) {
		t.Errorf("S01E01 titled Tide = %+v", keys)
	}
	for _, episode := range merged.Episodes {
		if place, noted := episode.Places[sourceTMDB]; noted && place == (Key{1, 9}) {
			t.Errorf("%s was placed by its day alone", episode.Title)
		}
	}
}

// A release named after one part of a split anime counts within that part.
func TestAReleaseUnderAnAnimeEntrysTitleCountsWithinIt(t *testing.T) {
	series := Series{Title: "Harbor Lights", IDs: IDs{TVDB: 9}, Entries: []AnimeEntry{
		{AniList: 1, Titles: []string{"Harbor Lights", "Shared Name"}},
		{AniList: 2, Titles: []string{"Harbor Lights Open Sea", "Shared Name"}},
		{AniList: 3, Titles: []string{"Harbor Lights Far Shore"}},
	}}
	for number := 1; number <= 2; number++ {
		series.Episodes = append(series.Episodes, Episode{Season: 1, Number: number})
	}
	for number := 1; number <= 5; number++ {
		series.Episodes = append(series.Episodes, Episode{Season: 2, Number: number})
	}
	service := Service{AnimeEntries: func(context.Context, int64) []AnimeEntryPlace {
		return []AnimeEntryPlace{{AniList: 3, Season: 2, Offset: 3}, {AniList: 1, Season: 1}, {AniList: 2, Season: 2}}
	}}
	service.addOrderNumbers(t.Context(), &series)

	for name, want := range map[string]string{
		"[Group] Harbor Lights Open Sea - 02 [1080p].mkv":  MediaRef(2, 2),
		"[Group] Harbor Lights Far Shore - 02 [1080p].mkv": MediaRef(2, 5),
	} {
		if keys, _ := readName(t, series, name); len(keys) != 1 || keys[0].MediaRef != want {
			t.Errorf("%s = %+v, want %s", name, keys, want)
		}
	}
	// The second entry ends where the third begins.
	if keys, _ := readName(t, series, "[Group] Harbor Lights Open Sea - 04 [1080p].mkv"); len(keys) != 1 || keys[0].MediaRef != "" {
		t.Errorf("a number past the entry = %+v, want the running number", keys)
	}
	for _, order := range series.Episodes[0].Orders {
		t.Errorf("the first entry is named only by the series' title and a shared one, got %v", order)
	}
	if len(series.Aliases) != 2 || !series.EntriesRead {
		t.Errorf("aliases = %v, read %v", series.Aliases, series.EntriesRead)
	}
}

type discList struct{ ShowSource }

func (discList) AlternateLists(context.Context, int64) ([]tvmaze.AlternateList, error) {
	return []tvmaze.AlternateList{{ID: 4, DVDRelease: true}, {ID: 5, CountryPremiere: true}}, nil
}

func (discList) AlternateEpisodes(_ context.Context, list int64) ([]tvmaze.AlternateEpisode, error) {
	number := func(n int) *int { return &n }
	one := func(at int, title string) tvmaze.AlternateEpisode {
		episode := tvmaze.AlternateEpisode{Season: 1, Number: number(at)}
		episode.Embedded.Episodes = []tvmaze.Episode{{Name: title, Airdate: "2020-01-01"}}
		return episode
	}
	if list != 4 {
		return []tvmaze.AlternateEpisode{one(9, "Arrival")}, nil
	}
	return []tvmaze.AlternateEpisode{one(2, "Arrival"), one(1, "Tide")}, nil
}

// Without TheTVDB's own orderings the disc order comes from the sources that list one.
func TestADiscOrderIsReadWhereTheTVDBGivesNone(t *testing.T) {
	series := Series{IDs: IDs{TVmaze: 7}, Episodes: []Episode{
		{Season: 1, Number: 1, Title: "Arrival", AirDate: "2020-01-01"}, {Season: 1, Number: 2, Title: "Tide", AirDate: "2020-01-01"},
	}}
	Service{TVmaze: discList{}}.addOrderNumbers(t.Context(), &series)
	if want := map[string]Key{"tvmaze:list:4": {1, 2}}; !reflect.DeepEqual(series.Episodes[0].Orders, want) {
		t.Errorf("orders = %v, want %v", series.Episodes[0].Orders, want)
	}
	if len(ToWrite(series, WriteOptions{}).Parts[0].ReplaceAltProviders) != 1 {
		t.Error("a later read cannot replace the stored place")
	}
}

// Only a number the series' own order has not aired is open to the others, and then they must agree.
func TestANumberTheOwnOrderLacksIsTakenWhereTheOthersAgree(t *testing.T) {
	series := Series{Episodes: []Episode{
		{Season: 1, Number: 1, Orders: map[string]Key{sourceTMDB: {2, 1}, sourceTVmaze: {2, 1}}},
		{Season: 1, Number: 2, Orders: map[string]Key{sourceTMDB: {3, 1}}},
		{Season: 1, Number: 3, Orders: map[string]Key{sourceTVmaze: {3, 1}}},
	}}
	if keys, rivals := readName(t, series, "Harbor.Lights.S02E01.1080p.mkv"); len(keys) != 1 || keys[0].MediaRef != MediaRef(1, 1) || rivals != nil {
		t.Errorf("S02E01 = %+v, rivals %v; want the one both list", keys, rivals)
	}
	if _, rivals := readName(t, series, "Harbor.Lights.S03E01.1080p.mkv"); !reflect.DeepEqual(rivals, [][]Key{{{1, 2}}, {{1, 3}}}) {
		t.Errorf("S03E01 rivals = %v, want both", rivals)
	}
}

// An episode listed for a later day has not aired, so another order's number for one that has is taken.
func TestAnUnairedEpisodeDoesNotHoldItsNumber(t *testing.T) {
	numbers := newNumbering([]library.SeriesEpisode{
		{Season: 1, Number: 1, Date: "2020-01-01", Orders: map[string]string{sourceTMDB: "s02:e01"}},
		{Season: 2, Number: 1, Date: "2020-06-01"},
	}, time.Date(2020, 3, 1, 0, 0, 0, 0, time.UTC))
	info, _ := parsetv.ParsePath("Harbor.Lights.S02E01.mkv", time.Date(2020, 3, 1, 0, 0, 0, 0, time.UTC))
	if keys, rivals := numbers.read(info, "Harbor.Lights.S02E01.mkv", 0); len(keys) != 1 || keys[0].MediaRef != MediaRef(1, 1) || rivals != nil {
		t.Errorf("S02E01 = %+v, rivals %v", keys, rivals)
	}
}
