package tv

import (
	"reflect"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/acquiring/indexer"
	"github.com/makearr/Solarr/internal/acquiring/judge"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/parsetv"
)

// The DVD order moves the first three episodes round (DVD E1 is aired E3), keeps the fourth, and puts the second
// season's opener at the end of the first.
func dvdEpisodes() []library.SeriesEpisode {
	dvd := func(ref string) map[string]string { return map[string]string{"tvdb:dvd": ref} }
	return []library.SeriesEpisode{
		{Season: 1, Number: 1, Title: "Harbor Lights", Date: "2025-03-01", Absolute: "1", RuntimeMs: 1_200_000, Orders: dvd("s01:e02")},
		{Season: 1, Number: 2, Title: "Salt Road", Date: "2025-03-08", Absolute: "2", RuntimeMs: 1_200_000, Orders: dvd("s01:e03")},
		{Season: 1, Number: 3, Title: "The Long Tide", Date: "2025-03-15", Absolute: "3", RuntimeMs: 2_400_000, Orders: dvd("s01:e01")},
		{Season: 1, Number: 4, Title: "Paper Gulls", Date: "2025-03-22", Absolute: "4", RuntimeMs: 1_200_000},
		{Season: 2, Number: 1, Title: "Night Ferry", Date: "2026-03-01", Absolute: "5", RuntimeMs: 1_200_000, Orders: dvd("s01:e05")},
	}
}

var readingDay = time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)

func refs(names ...string) []library.PartKey {
	keys := make([]library.PartKey, len(names))
	for index, name := range names {
		keys[index] = library.PartKey{MediaRef: name}
	}
	return keys
}

func TestANameIsReadByEveryStoredOrder(t *testing.T) {
	numbers := newNumbering(dvdEpisodes(), readingDay)
	cases := map[string]struct {
		duration time.Duration
		keys     []library.PartKey
		rivals   [][]Key
	}{
		// Aired E1 and DVD E1 differ and nothing else is said: the series' own order wins.
		"Example.Show.S01E01.1080p.WEB-DL-GRP": {keys: refs("s01:e01")},
		// The episode title chooses, in either direction.
		"Example.Show.S01E01.The.Long.Tide.1080p.WEB-DL-GRP":  {keys: refs("s01:e03")},
		"Example.Show.S01E01.Harbor.Lights.1080p.WEB-DL-GRP":  {keys: refs("s01:e01")},
		"Example Show - S01E01 - The Long Tide.mkv":           {keys: refs("s01:e03")},
		"Example.Show.S01E01.Something.Else.1080p.WEB-DL-GRP": {keys: refs("s01:e01")},
		// Both orders agree on E4, whatever it is called.
		"Example.Show.S01E04.Wrong.Title.1080p.WEB-DL-GRP": {keys: refs("s01:e04")},
		// Only the DVD order has an E5.
		"Example.Show.S01E05.1080p.WEB-DL-GRP": {keys: refs("s02:e01")},
		// A multi-episode name reads as a set: the same two episodes by either order.
		"Example.Show.S01E01E02.1080p.WEB-DL-GRP":    {keys: refs("s01:e01", "s01:e02")},
		"Example.Show.S01E01E02E03.1080p.WEB-DL-GRP": {keys: refs("s01:e01", "s01:e02", "s01:e03")},
		// A file's length chooses when only one reading fits it.
		"Example Show S01E01.mkv": {duration: 40 * time.Minute, keys: refs("s01:e03")},
	}
	for name, want := range cases {
		info, ok := parsetv.Parse(name, time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC))
		if !ok {
			t.Fatalf("%q does not parse", name)
		}
		keys, rivals := numbers.read(info, name, want.duration)
		if !reflect.DeepEqual(keys, want.keys) || !reflect.DeepEqual(rivals, want.rivals) {
			t.Errorf("%s: keys = %+v rivals = %v, want %+v %v", name, keys, rivals, want.keys, want.rivals)
		}
	}
}

func TestADateOrAnAbsoluteNumberChoosesBetweenReadings(t *testing.T) {
	numbers := newNumbering(dvdEpisodes(), readingDay)
	readings := [][]Key{{{1, 1}}, {{1, 3}}}
	for name, info := range map[string]parsetv.Info{
		"date":     {SeasonNumber: 1, EpisodeNumbers: []int{1}, AirDate: "2025-03-15"},
		"absolute": {SeasonNumber: 1, EpisodeNumbers: []int{1}, AbsoluteNumbers: []int{3}},
	} {
		if got, ok := numbers.choose(readings, info, "x", 0); !ok || !reflect.DeepEqual(got, []Key{{1, 3}}) {
			t.Errorf("%s: chose %v (%v), want S01E03", name, got, ok)
		}
	}
	if _, ok := numbers.choose(readings, parsetv.Info{AirDate: "2024-01-01"}, "x", 0); ok {
		t.Error("a date of neither reading chose one")
	}
}

// A series with no other order reads exactly as before, whatever the name says.
func TestASeriesWithOneOrderReadsAsBefore(t *testing.T) {
	episodes := dvdEpisodes()
	for index := range episodes {
		episodes[index].Orders = nil
	}
	numbers := newNumbering(episodes, readingDay)
	for _, name := range []string{"Example.Show.S01E01.The.Long.Tide.1080p.WEB-DL-GRP", "Example.Show.S01E05.1080p.WEB-DL-GRP"} {
		info := parsed(t, name)
		keys, rivals := numbers.read(info, name, 40*time.Minute)
		if !reflect.DeepEqual(keys, numbers.scene.partKeys(info)) || rivals != nil {
			t.Errorf("%s: keys = %+v rivals = %v, want the plain numbers", name, keys, rivals)
		}
	}
}

// A number TheXEM maps is what releases carry, so the other orders are not asked.
func TestASceneNumberHasOneReading(t *testing.T) {
	episodes := dvdEpisodes()
	episodes[2].Scene = "s01:e01"
	numbers := newNumbering(episodes, readingDay)
	info := parsed(t, "Example.Show.S01E01.1080p.WEB-DL-GRP")
	keys, rivals := numbers.read(info, "Example.Show.S01E01.1080p.WEB-DL-GRP", 0)
	if !reflect.DeepEqual(keys, refs("s01:e03")) || rivals != nil {
		t.Errorf("keys = %+v rivals = %v, want the scene's S01E03", keys, rivals)
	}
}

func wantedSeason(episodes []library.SeriesEpisode, season int, missing ...int) wanted {
	w := wanted{season: season, title: "Example Show", missing: map[int]library.SeriesEpisode{}, scene: newSceneNumbers(episodes), numbers: newNumbering(episodes, readingDay)}
	for _, episode := range episodes {
		for _, number := range missing {
			if episode.Season == season && episode.Number == number {
				w.missing[number] = episode
			}
		}
	}
	w.names = parsetv.CleanTitleSet(w.title, w.aliases)
	return w
}

// The live case: a search for one episode of a series whose aired and DVD orders differ. Releases naming another
// episode's title go to that episode; the ones saying nothing are not taken on their own.
func TestASearchReadsReleasesByBothOrders(t *testing.T) {
	w := wantedSeason(dvdEpisodes(), 1, 1)
	for name, want := range map[string]struct {
		covered   []int
		ambiguous bool
	}{
		"Example.Show.S01E01.1080p.WEB-DL-GRP":               {covered: []int{1}},
		"Example.Show.S01E01.The.Long.Tide.1080p.WEB-DL-GRP": {},
		"Example.Show.S01E02.Harbor.Lights.1080p.WEB-DL-GRP": {covered: []int{1}},
		"Example.Show.S01E01.Harbor.Lights.1080p.WEB-DL-GRP": {covered: []int{1}},
	} {
		info := parsed(t, name)
		covered, _ := w.coverageOf(info, false, name)
		if len(covered) == 0 {
			covered = nil
		}
		if got := w.ambiguousNumbering(info, name) != nil; !reflect.DeepEqual(covered, want.covered) || got != want.ambiguous {
			t.Errorf("%s: covered %v ambiguous %v, want %v %v", name, covered, got, want.covered, want.ambiguous)
		}
	}
}

// A series whose DVD seasons are cut differently still gets its packs on their own, by its own order.
func TestASeasonPackIsTakenByTheSeriesOwnOrder(t *testing.T) {
	for name, want := range map[string]struct {
		season  int
		missing []int
		covered []int
	}{
		"Example.Show.S01.1080p.WEB-DL-GRP": {season: 1, missing: []int{1, 2}, covered: []int{1, 2}},
		// DVD season 1 also holds the aired S02E01, which the series' own season 2 is asked for.
		"Example.Show.S02.1080p.WEB-DL-GRP": {season: 2, missing: []int{1}, covered: []int{1}},
		"Example.Show.S01.720p.WEB-DL-GRP":  {season: 2, missing: []int{1}},
	} {
		w := wantedSeason(dvdEpisodes(), want.season, want.missing...)
		info := parsed(t, name)
		covered, _ := w.coverageOf(info, false, name)
		if len(covered) == 0 {
			covered = nil
		}
		if !reflect.DeepEqual(covered, want.covered) || w.ambiguousNumbering(info, name) != nil {
			t.Errorf("%s for season %d: covered %v ambiguous %v, want %v and none", name, want.season, covered, w.ambiguousNumbering(info, name), want.covered)
		}
	}
	// A season only the DVD order has is read by it.
	episodes := dvdEpisodes()
	episodes[0].Orders = map[string]string{"tvdb:dvd": "s03:e01"}
	w := wantedSeason(episodes, 1, 1)
	name := "Example.Show.S03.1080p.WEB-DL-GRP"
	if covered, _ := w.coverageOf(parsed(t, name), false, name); !reflect.DeepEqual(covered, []int{1}) {
		t.Errorf("%s: covered %v, want [1]", name, covered)
	}
}

func TestAnAmbiguityCarriesBothEpisodesAsDataAndChoices(t *testing.T) {
	numbers := newNumbering(dvdEpisodes(), readingDay)
	rivals := [][]Key{{{1, 1}}, {{1, 3}}}
	want := model.Rejection{Rule: model.RuleAmbiguousNumbering, Field: "episode", Wanted: `S01E01 "Harbor Lights"`, Got: `S01E03 "The Long Tide"`,
		Choices: []model.PartChoice{{Label: `S01E01 "Harbor Lights"`, Parts: []string{"s01:e01"}}, {Label: `S01E03 "The Long Tide"`, Parts: []string{"s01:e03"}}}}
	if got := numbers.ambiguity(rivals); !reflect.DeepEqual(got, want) {
		t.Errorf("rejection = %+v, want %+v", got, want)
	}
	choices := numbers.choices("1234", rivals)
	if len(choices) != 2 || choices[0].ExternalID.ExternalID != "1234:1:1" || choices[1].ExternalID.ExternalID != "1234:1:3" || !hasPartChoice(choices[0]) {
		t.Errorf("choices = %+v", choices)
	}
	if got, ok := among(rivals, []string{"s01:e03", "s01:e04"}); !ok || !reflect.DeepEqual(got, refs("s01:e03")) {
		t.Errorf("among the grabbed: %+v %v, want S01E03", got, ok)
	}
	if _, ok := among(rivals, []string{"s01:e01", "s01:e03"}); ok {
		t.Error("a grab holding both readings chose one")
	}
}

// The bitrate of a pack is its size over every episode it holds, not over the one season searched for.
func TestAPackOfSeveralSeasonsCountsTheEpisodesOfAll(t *testing.T) {
	var episodes []library.SeriesEpisode
	for season := 1; season <= 3; season++ {
		for number := 1; number <= 4; number++ {
			episodes = append(episodes, library.SeriesEpisode{Season: season, Number: number})
		}
	}
	w := wantedSeason(episodes, 2, 1, 2, 3, 4)
	w.allCount = 4
	for name, want := range map[string]int{
		"Example.Show.S02.1080p.WEB-DL-GRP":     4,
		"Example.Show.S01-S03.1080p.WEB-DL-GRP": 12,
		"Example.Show.S07-S08.1080p.WEB-DL-GRP": 4,
	} {
		if got := w.packSize(parsed(t, name)); got != want {
			t.Errorf("%s holds %d episodes, want %d", name, got, want)
		}
	}
}

func TestAReleaseNumberedByTheOtherSeriesIsNotAmbiguousInThisOnesOrders(t *testing.T) {
	w := wantedSeason(dvdEpisodes(), 1, 1)
	w.broadcasts = []broadcastNumbering{{title: "Other Show", names: parsetv.CleanTitleSet("Other Show", nil), numbers: map[Key]int{{1, 1}: 1}}}
	release, ok := seasonSpec{}.Read(w, indexer.RawItem{Title: "Other.Show.S01E01.1080p.WEB-DL-GRP", SizeBytes: 2e9}, judge.Conn{Impl: "newznab"}, addNowForTest)
	if !ok || release.Plausible != nil {
		t.Errorf("read = %v, checked further = %v; want it taken by the other series' number alone", ok, release.Plausible != nil)
	}
}
