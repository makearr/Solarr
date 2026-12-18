package library_test

import (
	"fmt"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
)

type crossoverFixture struct {
	t          *testing.T
	opened     *store.Store
	series     library.Series
	desired    library.Desired
	crossovers library.Crossovers
}

func newCrossoverFixture(t *testing.T) crossoverFixture {
	opened, _ := newLibrary(t)
	return crossoverFixture{t: t, opened: opened, series: library.NewSeries(opened), desired: library.NewDesired(opened), crossovers: library.NewCrossovers(opened)}
}

func minutes(m int64) *int64 { v := m * 60_000; return &v }

// show adds a series of the parts, each with the people credited on it, and answers its work.
func (f crossoverFixture) show(title, id, network string, parts map[string]crossoverPart) int64 {
	write := sampleSeries()
	write.Work.CanonicalTitle, write.Work.SortTitle = title, title
	write.IDs = []library.ExternalIDWrite{{Provider: "tvdb", ExternalID: id}}
	write.Network = network
	write.Parts = nil
	write.Credits = nil
	for ref, part := range parts {
		write.Parts = append(write.Parts, library.SeriesPartWrite{MediaRef: ref, SortKey: ref, Title: part.title, RuntimeMs: minutes(part.minutes), Date: "2016-03-31", MonitoredIfNew: true})
		for _, person := range part.people {
			write.Credits = append(write.Credits, library.SeriesCreditWrite{
				Provider: "tmdb", ExternalID: person, Name: "Person " + person, Role: "guest_star", PartRef: ref,
			})
		}
	}
	result, err := f.series.Upsert(f.t.Context(), seriesAt, write)
	if err != nil {
		f.t.Fatal(err)
	}
	if _, err := f.desired.EnsureSeasonItem(f.t.Context(), library.SeasonRequest{WorkID: result.WorkID, MediaRef: "s01", SortKey: "s01", CategoryID: 1, ProfileID: 1, Monitored: true}); err != nil {
		f.t.Fatal(err)
	}
	return result.WorkID
}

// hold attaches a 45-minute video with the phash to the work's episode.
func (f crossoverFixture) hold(workID int64, ref string, phash uint64) {
	physical := library.NewPhysical(f.opened)
	name := fmt.Sprintf("%d-%s.mkv", workID, ref)
	registered, err := physical.RegisterBatch(f.t.Context(), 1, []library.PhysicalFile{{RelPath: name, SizeBytes: 1, QuickHash: name, FirstSeenAt: seriesAt}})
	if err != nil {
		f.t.Fatal(err)
	}
	id := registered[0].MediaObjectID
	if _, err := f.opened.WriteDB().ExecContext(f.t.Context(), `UPDATE media_object SET kind = 'video', duration_ms = 2700000 WHERE id = ?`, id); err != nil {
		f.t.Fatal(err)
	}
	if err := physical.SetVideoPhash(f.t.Context(), id, phash, seriesAt); err != nil {
		f.t.Fatal(err)
	}
	if _, err := f.series.AttachFiles(f.t.Context(), seriesAt, workID, 1, []library.SeriesFileLink{{MediaObjectID: id, Parts: []library.PartKey{{MediaRef: ref}}}}); err != nil {
		f.t.Fatal(err)
	}
}

type crossoverPart struct {
	title   string
	minutes int64
	people  []string
}

func cast(n int, skip ...int) []string {
	var out []string
next:
	for i := 1; i <= n; i++ {
		for _, s := range skip {
			if s == i {
				continue next
			}
		}
		out = append(out, fmt.Sprint("p", i))
	}
	return out
}

func TestCrossoverEpisodesAreFoundByCastLengthAndAnEpisodeTitle(t *testing.T) {
	f := newCrossoverFixture(t)
	f.show("Show A", "1", "Channel One", map[string]crossoverPart{
		"s01:e01": {"Pilot", 45, cast(5)},
		"s01:e02": {"The Big Crossover", 44, cast(5)},
		"s01:e03": {"Long Night", 40, cast(5)},
		"s01:e04": {"Same Name Different Cast", 45, cast(5)},
		"s01:e05": {"No Cast Data", 45, nil},
	})
	f.show("Show B", "2", "Channel Two", map[string]crossoverPart{
		"s01:e01": {"Pilot", 45, cast(5)},
		"s01:e02": {"The Big Crossover", 45, cast(5, 5)},
		"s01:e03": {"Long Night", 95, cast(5)},
		"s01:e04": {"Same Name Different Cast", 45, []string{"x1", "x2", "x3", "x4", "x5"}},
		"s01:e05": {"No Cast Data", 45, nil},
	})

	// Two series of one network that list one specific title on one day, of one length: the same broadcast, cast data or not.
	f.show("Docs", "3", "Channel One", map[string]crossoverPart{"s01:e01": {"A Long Night On The Moon", 59, nil}})
	f.show("Sunrise", "4", "Channel One", map[string]crossoverPart{"s01:e01": {"A Long Night On The Moon", 60, nil}})

	found, err := f.crossovers.Suggestions(t.Context(), "tv", 1, 50)
	if err != nil {
		t.Fatal(err)
	}
	titles := map[string]bool{}
	for _, suggestion := range found {
		titles[suggestion.Title] = suggestion.Certain()
	}
	if len(titles) != 3 || !titles["The Big Crossover"] || titles["No Cast Data"] || !titles["A Long Night On The Moon"] {
		t.Errorf("suggestions = %v; want the crossover and the same-network one certain, the one with no cast data only a suggestion, not a pilot, not a 40 and a 95 minute episode, not casts that share no one", titles)
	}

	linked, err := f.crossovers.LinkCertain(t.Context(), "tv", 1)
	if err != nil || linked != 2 {
		t.Fatalf("linked %d, %v; want the two pairs the evidence settles", linked, err)
	}
	after, _ := f.crossovers.Suggestions(t.Context(), "tv", 1, 50)
	if len(after) != 1 || after[0].Title != "No Cast Data" {
		t.Fatalf("after linking: %+v", after)
	}

	// A person who unlinks it is believed: detection does not link the pair again.
	pair := found[0]
	for _, suggestion := range found {
		if suggestion.Certain() {
			pair = suggestion
		}
	}
	if err := f.crossovers.UnlinkSameContent(t.Context(), pair.PartID, pair.OtherPartID); err != nil {
		t.Fatal(err)
	}
	if again, err := f.crossovers.LinkCertain(t.Context(), "tv", 1); err != nil || again != 0 {
		t.Errorf("an unlinked pair was linked again: %d, %v", again, err)
	}
}

// Episodes of two series whose files show the same pictures are suggested whatever their titles: linked unasked on the
// same day, left to a person on different days (one video filed under two series is as often a misfiled copy). Files
// 10 bits apart, or two episodes of one series, are not one broadcast.
func TestCrossoverEpisodesAreFoundByTheirPictures(t *testing.T) {
	f := newCrossoverFixture(t)
	first := f.show("Show A", "1", "Channel One", map[string]crossoverPart{"s01:e01": {"Night One", 45, nil}, "s01:e02": {"Night Two", 45, nil}})
	second := f.show("Show B", "2", "Channel Two", map[string]crossoverPart{"s01:e01": {"Another Name", 45, nil}, "s01:e02": {"Yet Another", 45, nil}})
	third := f.show("Show C", "3", "Channel Three", map[string]crossoverPart{"s01:e01": {"A Third Name", 45, nil}})
	fourth := f.show("Show D", "4", "Channel Four", map[string]crossoverPart{"s01:e01": {"Opening", 45, nil}, "s01:e02": {"Same Opening", 45, nil}})
	if _, err := f.opened.WriteDB().ExecContext(t.Context(), `UPDATE work_part SET date = '2024-01-01' WHERE work_id = ?`, third); err != nil {
		t.Fatal(err)
	}
	const far = uint64(0xFFFFFFFF00000000)
	f.hold(first, "s01:e01", 0)
	f.hold(second, "s01:e01", 0x3F)
	f.hold(third, "s01:e01", 0)
	f.hold(first, "s01:e02", far)
	f.hold(second, "s01:e02", far^0x3FF)
	f.hold(fourth, "s01:e01", 0xAAAAAAAAAAAAAAAA)
	f.hold(fourth, "s01:e02", 0xAAAAAAAAAAAAAAAA)

	found, err := f.crossovers.Suggestions(t.Context(), "tv", 1, 50)
	if err != nil {
		t.Fatal(err)
	}
	type pair struct {
		works            string
		filesMatch, sure bool
	}
	var got []pair
	for _, suggestion := range found {
		got = append(got, pair{suggestion.WorkTitle + "+" + suggestion.OtherWorkTitle, suggestion.FilesMatch, suggestion.Certain()})
	}
	want := []pair{{"Show A+Show B", true, true}, {"Show A+Show C", true, false}, {"Show B+Show C", true, false}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("suggestions = %v, want %v", got, want)
	}
	if found[0].OtherTitle != "Another Name" || found[1].OtherDate != "2024-01-01" {
		t.Errorf("the other episode's title and day: %+v", found[:2])
	}

	linked, err := f.crossovers.LinkCertain(t.Context(), "tv", 1)
	if err != nil || linked != 1 {
		t.Fatalf("linked %d, %v; want the same-day pair only", linked, err)
	}
}
