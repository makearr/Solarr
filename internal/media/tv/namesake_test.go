package tv_test

import (
	"context"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/media/tv"
	"github.com/makearr/Solarr/internal/metadata/skyhook"
	"github.com/makearr/Solarr/internal/metadata/tvmaze"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

// namesakes answers every search with the same hits, or with only the first on the odd calls when fickle.
type namesakes struct {
	series   []skyhook.Series
	fickle   bool
	searches *atomic.Int32
	// silent says another source did not answer the search.
	silent bool
}

func (n namesakes) Series(_ context.Context, id int64) (skyhook.Series, error) {
	at := slices.IndexFunc(n.series, func(s skyhook.Series) bool { return s.TVDBID == id })
	return n.series[at], nil
}

func (n namesakes) Search(ctx context.Context, _ string) ([]skyhook.Series, error) {
	if n.silent {
		httpx.Tell(ctx, httpx.Silence{Source: "tmdb"})
	}
	hits := slices.Clone(n.series)
	if n.fickle && n.searches.Add(1)%2 == 0 {
		hits = hits[1:]
	}
	for i := range hits {
		hits[i].Episodes = nil
	}
	return hits, nil
}

// show is a series of seasons of three episodes, titled "Part <season> <number>".
func show(id int64, title string, minutes int, seasons ...int) skyhook.Series {
	series := skyhook.Series{TVDBID: id, Title: title, Runtime: minutes}
	for _, season := range seasons {
		for number := 1; number <= 3; number++ {
			series.Episodes = append(series.Episodes, skyhook.Episode{
				SeasonNumber: season, EpisodeNumber: number, Runtime: minutes,
				Title: "Harbour " + strconv.Itoa(season) + " " + strconv.Itoa(number),
			})
		}
	}
	return series
}

// matchDownloads is the TheTVDB id each named download unit is placed with, "" when it is left to a person.
func matchDownloads(t *testing.T, sky tv.SeriesSource, minutes int, names ...string) []string {
	t.Helper()
	out, _, _ := matchUnder(t.Context(), t, sky, minutes, names...)
	return out
}

// matchUnder is matchDownloads under ctx, with the units it asked about.
func matchUnder(ctx context.Context, t *testing.T, sky tv.SeriesSource, minutes int, names ...string) ([]string, []inspect.Unit, []batch.UnitMatch) {
	t.Helper()
	service, opened := newService(t, sky, fakeTVmaze{err: tvmaze.ErrNotFound})
	fake := clock.NewFakeAtEpoch()
	fake.Set(addNow)
	reader := library.NewSeriesReader(opened)
	matcher := tv.NewMatcher(tv.Matcher{
		Resolver: tv.Resolver{Service: service, Reader: reader, Clock: fake, Categories: categories{}},
		Reader:   reader, FS: fsx.NewMem(fake), Clock: clock.NewSystem(),
	})
	request := batch.MatchRequest{CategoryID: 3, SourcePath: "/downloads", Scanned: map[string]batch.ScannedFile{}}
	for _, name := range names {
		path := name + "/" + name + ".mkv"
		request.Units = append(request.Units, inspect.Unit{Directory: name, Media: []inspect.File{{RelPath: path, SizeBytes: 1 << 30, Class: inspect.ClassMedia}}})
		probe := batch.ScannedFile{}
		probe.Probe.Measured.Duration = time.Duration(minutes) * time.Minute
		request.Scanned[path] = probe
	}
	out := []string{}
	matches := matcher.MatchUnits(ctx, request)
	for _, match := range matches {
		id := ""
		if match.External != nil {
			id = match.External.ExternalID
		}
		out = append(out, id)
	}
	return out, request.Units, matches
}

func TestMarkedTitleNeedsMoreThanItsName(t *testing.T) {
	marked := []skyhook.Series{show(11, "Lantern (IL)", 45, 1, 2), show(12, "Lantern: The Women Who Built It", 60, 1, 2)}
	for _, c := range []struct {
		name    string
		minutes int
		units   []string
		want    []string
	}{
		{"no length, no title", 0, []string{"Lantern.S01E02.1080p.WEB"}, []string{""}},
		{"length agrees", 46, []string{"Lantern.S01E02.1080p.WEB"}, []string{"11"}},
		{"length far off", 90, []string{"Lantern.S01E02.1080p.WEB"}, []string{""}},
		{"title agrees", 0, []string{"Lantern.S01E02.Harbour.1.2.1080p.WEB"}, []string{"11"}},
		{"title of another show", 45, []string{"Lantern.S01E02.Awakening.1080p.WEB"}, []string{""}},
		{"a sibling's title speaks for all", 45, []string{"Lantern.S01E02.Awakening.1080p.WEB", "Lantern.S01E03.1080p.WEB"}, []string{"", ""}},
		{"an episode it lacks", 45, []string{"Lantern.S07E02.1080p.WEB"}, []string{""}},
		{"the mark is in the name", 0, []string{"Lantern.IL.S01E02.1080p.WEB"}, []string{"11"}},
	} {
		got := matchDownloads(t, namesakes{series: marked}, c.minutes, c.units...)
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestNamesakesToldApart(t *testing.T) {
	same := []skyhook.Series{show(21, "Beacon", 30, 1, 2, 3), show(22, "Beacon (1995)", 50, 1, 2), show(23, "Beacon (2017)", 130, 1, 2, 3)}
	for _, c := range []struct {
		name    string
		minutes int
		units   []string
		want    []string
	}{
		{"one lacks the season and another runs too long", 30, []string{"Beacon.S03E01.1080p.WEB"}, []string{"21"}},
		{"the length decides", 130, []string{"Beacon.S02E01.1080p.WEB"}, []string{"23"}},
		{"nothing decides", 0, []string{"Beacon.S02E01.1080p.WEB"}, []string{""}},
		{"an episode none has", 30, []string{"Beacon.S09E01.1080p.WEB"}, []string{""}},
		{"only one has its title", 0, []string{"Beacon.S03E01.Harbour.3.1.1080p.WEB"}, []string{""}},
	} {
		got := matchDownloads(t, namesakes{series: same}, c.minutes, c.units...)
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestUnitsOfOneShowGetOneAnswer(t *testing.T) {
	sky := namesakes{series: []skyhook.Series{show(31, "Cove (IL)", 45, 1), show(32, "Cove Makers", 45, 1)}, fickle: true, searches: &atomic.Int32{}}
	got := matchDownloads(t, sky, 45, "Cove.S01E01.1080p.WEB", "Cove.S01E02.1080p.WEB", "Cove.S01E03.1080p.WEB")
	if !slices.Equal(got, []string{"31", "31", "31"}) || sky.searches.Load() != 1 {
		t.Errorf("%q after %d searches", got, sky.searches.Load())
	}
}

func TestLengthOutweighsASeasonThatCountsRight(t *testing.T) {
	long := show(41, "Wharf", 30, 1)
	long.Episodes = append(long.Episodes, skyhook.Episode{SeasonNumber: 1, EpisodeNumber: 4, Runtime: 30, Title: "Harbour 1 4"})
	sky := namesakes{series: []skyhook.Series{long, show(42, "Wharf (1995)", 60, 1)}}
	got := matchDownloads(t, sky, 30, "Wharf.S01E01.1080p.WEB", "Wharf.S01E02.1080p.WEB", "Wharf.S01E03.1080p.WEB")
	if !slices.Equal(got, []string{"41", "41", "41"}) {
		t.Errorf("%q", got)
	}
}

func TestASilentSourceLeavesATitleThatIsOnlyNearlyTheNames(t *testing.T) {
	for _, c := range []struct {
		name  string
		title string
		want  string
	}{
		{"its own title", "Quay", "51"},
		{"marked", "Quay (IL)", ""},
		{"but for an article", "The Quay", ""},
	} {
		sky := namesakes{series: []skyhook.Series{show(51, c.title, 45, 1)}, silent: true}
		got := matchDownloads(t, sky, 45, "Quay.S01E01.1080p.WEB", "Quay.S01E02.1080p.WEB")
		if !slices.Equal(got, []string{c.want, c.want}) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestUnitsSharingALookupAllWaitForTheSilentSource(t *testing.T) {
	sky := namesakes{series: []skyhook.Series{show(61, "Jetty (IL)", 45, 1)}, silent: true}
	ctx, heard := batch.Listen(t.Context())
	_, units, _ := matchUnder(ctx, t, sky, 45, "Jetty.S01E01.1080p.WEB", "Jetty.S01E02.1080p.WEB", "Jetty.S01E03.1080p.WEB")
	for _, unit := range units {
		if silence, silent := heard.Silent(unit); !silent || silence.Source != "tmdb" {
			t.Errorf("%s waits for %q, %v", unit.Directory, silence.Source, silent)
		}
	}
}
