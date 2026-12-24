package tv_test

import (
	"context"
	"errors"
	"fmt"
	"path"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/media/tv"
	"github.com/makearr/Solarr/internal/metadata/skyhook"
	"github.com/makearr/Solarr/internal/metadata/tvmaze"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/mediatool"
	"github.com/makearr/Solarr/internal/scanning/scan"
)

const scanRoot = "/library"

type categories struct{}

func (categories) Category(int64) (settings.Category, bool)             { return settings.Category{}, false }
func (categories) ProfileFor(_ settings.Category, fallback int64) int64 { return fallback }

// searchSkyhook answers a search with the one series and the full series for any id.
type searchSkyhook struct{ series skyhook.Series }

func (s searchSkyhook) Series(context.Context, int64) (skyhook.Series, error) { return s.series, nil }
func (s searchSkyhook) Search(context.Context, string) ([]skyhook.Series, error) {
	hit := s.series
	hit.Episodes = nil
	return []skyhook.Series{hit}, nil
}

// choosing is a library whose scan policy is the given TV monitor choice.
type choosing struct{ policy string }

func (c choosing) Category(int64) (settings.Category, bool) {
	return settings.Category{TVMonitor: c.policy}, true
}
func (choosing) ProfileFor(_ settings.Category, fallback int64) int64 { return fallback }

func newConsumer(t *testing.T, sky tv.SeriesSource) (tv.Consumer, *store.Store, *fsx.Mem) {
	return newConsumerIn(t, sky, categories{})
}

type scanCategories interface {
	Category(int64) (settings.Category, bool)
	ProfileFor(settings.Category, int64) int64
}

func newConsumerIn(t *testing.T, sky tv.SeriesSource, policy scanCategories) (tv.Consumer, *store.Store, *fsx.Mem) {
	t.Helper()
	opened := newLibrary(t)
	fake := clock.NewFakeAtEpoch()
	fake.Set(addNow)
	fsys := fsx.NewMem(fake)
	if err := fsys.MkdirAll(scanRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	service := tv.Service{Skyhook: sky, TVmaze: fakeTVmaze{err: tvmaze.ErrNotFound}, Series: library.NewSeries(opened), Exclusions: library.NewExclusions(opened), Desired: library.NewDesired(opened), Clock: fake}
	consumer := tv.NewConsumer(tv.ConsumerConfig{
		FS: fsys, Physical: library.NewPhysical(opened), Unidentified: library.NewUnidentified(opened), Service: service,
		Clock: fake, Categories: policy,
		Matcher: tv.NewMatcher(tv.Matcher{
			Resolver: tv.Resolver{Service: service, Reader: library.NewSeriesReader(opened), Clock: fake, DefaultProfileID: 1, Categories: policy},
			FS:       fsys, Clock: fake, Reader: library.NewSeriesReader(opened),
		}),
	})
	return consumer, opened, fsys
}

func writeVideo(t *testing.T, fsys *fsx.Mem, rel string) scan.Observed {
	t.Helper()
	absolute := path.Join(scanRoot, rel)
	if err := fsys.MkdirAll(path.Dir(absolute), 0o755); err != nil {
		t.Fatal(err)
	}
	file, err := fsys.Create(absolute)
	if err != nil {
		t.Fatal(err)
	}
	content := []byte("video " + rel)
	_, _ = file.Write(content)
	_ = file.Close()
	return scan.Observed{
		File:  scan.Found{RelPath: rel, SizeBytes: int64(len(content)), ModTime: time.Unix(0, 0)},
		Probe: mediatool.Probe{Path: absolute},
	}
}

func TestScanAddsTheSeriesAndAttachesEpisodes(t *testing.T) {
	sky := fixtureSkyhook()
	consumer, opened, fsys := newConsumer(t, searchSkyhook{series: sky})
	batch := []scan.Observed{
		writeVideo(t, fsys, "Example Show/Season 1/Example Show - S01E01 - Episode.mkv"),
		writeVideo(t, fsys, "Example Show/Season 1/Example Show - S01E02 - Episode.mkv"),
	}
	if err := consumer.Observe(t.Context(), settings.RootFolder{ID: 1, Path: scanRoot, Online: true}, 3, batch); err != nil {
		t.Fatal(err)
	}

	reader := library.NewSeriesReader(opened)
	list, err := seriesIn(t.Context(), opened, 3)
	if err != nil || len(list) != 1 {
		t.Fatalf("list = %+v, %v", list, err)
	}
	// "Existing": only the two episodes with files are wanted, and both are present.
	if !list[0].Monitored {
		t.Error("a season whose episodes were found on disk is monitored")
	}
	if c := list[0].Counts; c.Monitored != 2 || c.Present != 2 || c.Total != 5 {
		t.Errorf("counts = %+v", c)
	}
	detail, err := reader.GetOf(t.Context(), tv.MediaType, 3, list[0].WorkID, addNow)
	if err != nil {
		t.Fatal(err)
	}
	present := 0
	for _, episode := range detail.Episodes {
		if episode.Present {
			present++
		}
	}
	if present != 2 {
		t.Errorf("present episodes = %d", present)
	}
}

// A file that disappears between the probe and the hash is left for the next scan; the rest of the batch is recorded (K-9).
func TestScanSkipsAFileThatVanishedBeforeItWasHashed(t *testing.T) {
	consumer, opened, fsys := newConsumer(t, searchSkyhook{series: fixtureSkyhook()})
	gone := writeVideo(t, fsys, "Example Show/Season 1/Example Show - S01E01 - Episode.mkv")
	kept := writeVideo(t, fsys, "Example Show/Season 1/Example Show - S01E02 - Episode.mkv")
	if err := fsys.Remove(path.Join(scanRoot, gone.File.RelPath)); err != nil {
		t.Fatal(err)
	}
	if err := consumer.Observe(t.Context(), settings.RootFolder{ID: 1, Path: scanRoot, Online: true}, 3, []scan.Observed{gone, kept}); err != nil {
		t.Fatalf("Observe: %v, want the vanished file skipped", err)
	}
	list, err := seriesIn(t.Context(), opened, 3)
	if err != nil || len(list) != 1 || list[0].Counts.Present != 1 {
		t.Errorf("series = %+v, %v; want one with the one surviving episode present", list, err)
	}
}

func TestScanMonitorsWhatTheLibraryAsksFor(t *testing.T) {
	for policy, want := range map[string]int64{settings.TVMonitorExisting: 2, settings.TVMonitorAll: 5, settings.TVMonitorNone: 0} {
		consumer, opened, fsys := newConsumerIn(t, searchSkyhook{series: fixtureSkyhook()}, choosing{policy: policy})
		batch := []scan.Observed{
			writeVideo(t, fsys, "Example Show/Season 1/Example Show - S01E01 - Episode.mkv"),
			writeVideo(t, fsys, "Example Show/Season 1/Example Show - S01E02 - Episode.mkv"),
		}
		if err := consumer.Observe(t.Context(), settings.RootFolder{ID: 1, Path: scanRoot, Online: true}, 3, batch); err != nil {
			t.Fatal(err)
		}
		list, err := seriesIn(t.Context(), opened, 3)
		if err != nil || len(list) != 1 {
			t.Fatalf("%s: list = %+v, %v", policy, list, err)
		}
		if got := list[0].Counts.Monitored; got != want {
			t.Errorf("tv_monitor %q: %d episodes monitored, want %d", policy, got, want)
		}
	}
}

func TestAnExcludedSeriesIsNeitherAddedNorQueued(t *testing.T) {
	consumer, opened, fsys := newConsumer(t, searchSkyhook{series: fixtureSkyhook()})
	if err := library.NewExclusions(opened).Exclude(t.Context(), addNow, "tv", "Example Show", []library.ExternalIDWrite{{Provider: "tvdb", ExternalID: "1234"}}); err != nil {
		t.Fatal(err)
	}
	batch := []scan.Observed{writeVideo(t, fsys, "Example Show/Season 1/Example Show - S01E01 - Episode.mkv")}
	if err := consumer.Observe(t.Context(), settings.RootFolder{ID: 1, Path: scanRoot, Online: true}, 3, batch); err != nil {
		t.Fatal(err)
	}
	if list, _ := seriesIn(t.Context(), opened, 3); len(list) != 0 {
		t.Errorf("an excluded series was added: %+v", list)
	}
	queued, err := librarydb.New(opened.Read()).CountUnidentified(t.Context(), librarydb.CountUnidentifiedParams{FilterRootFolders: 0, RootFolderIds: "[]"})
	if err != nil || queued != 0 {
		t.Errorf("queued = %d, err = %v; an excluded series' files are left alone, not sent to review", queued, err)
	}
}

func TestScanQueuesAFolderItCannotPlace(t *testing.T) {
	sky := fixtureSkyhook()
	sky.Title = "Something Else Entirely"
	consumer, opened, fsys := newConsumer(t, searchSkyhook{series: sky})
	batch := []scan.Observed{writeVideo(t, fsys, "Unknown Folder/Unknown Folder - S01E01.mkv")}
	if err := consumer.Observe(t.Context(), settings.RootFolder{ID: 1, Path: scanRoot, Online: true}, 3, batch); err != nil {
		t.Fatal(err)
	}
	if list, _ := seriesIn(t.Context(), opened, 3); len(list) != 0 {
		t.Errorf("nothing should have been added: %+v", list)
	}
	queued, err := librarydb.New(opened.Read()).CountUnidentified(t.Context(), librarydb.CountUnidentifiedParams{FilterRootFolders: 0, RootFolderIds: "[]"})
	if err != nil || queued != 1 {
		t.Errorf("queued = %d, %v", queued, err)
	}
}

// switchSkyhook finds nothing until it is switched on, like a provider that was down at the first scan.
type switchSkyhook struct {
	on     *bool
	series skyhook.Series
}

func (s switchSkyhook) Series(ctx context.Context, id int64) (skyhook.Series, error) {
	return searchSkyhook{series: s.series}.Series(ctx, id)
}
func (s switchSkyhook) Search(ctx context.Context, term string) ([]skyhook.Series, error) {
	if !*s.on {
		return nil, nil
	}
	return searchSkyhook{series: s.series}.Search(ctx, term)
}

func TestAFileQueuedForReviewLeavesTheQueueOnceALaterScanPlacesIt(t *testing.T) {
	on := false
	consumer, opened, fsys := newConsumer(t, switchSkyhook{on: &on, series: fixtureSkyhook()})
	root := settings.RootFolder{ID: 1, Path: scanRoot, Online: true}
	batch := []scan.Observed{writeVideo(t, fsys, "Example Show/Season 1/Example Show - S01E01 - Episode.mkv")}
	queued := func() int64 {
		n, err := librarydb.New(opened.Read()).CountUnidentified(t.Context(), librarydb.CountUnidentifiedParams{FilterRootFolders: 0, RootFolderIds: "[]"})
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if err := consumer.Observe(t.Context(), root, 3, batch); err != nil {
		t.Fatal(err)
	}
	if queued() != 1 {
		t.Fatalf("queued = %d after the first scan, want the file waiting for review", queued())
	}
	on = true
	if err := consumer.Observe(t.Context(), root, 3, batch); err != nil {
		t.Fatal(err)
	}
	if queued() != 0 {
		t.Errorf("queued = %d after the file was placed, want the review entry gone", queued())
	}
}

func TestScanFindsASeriesAlreadyInTheLibraryByAliasAndMultiEpisodeFiles(t *testing.T) {
	sky := fixtureSkyhook()
	consumer, opened, fsys := newConsumer(t, searchSkyhook{series: sky})
	root := settings.RootFolder{ID: 1, Path: scanRoot, Online: true}
	first := []scan.Observed{writeVideo(t, fsys, "Example Show/Season 1/Example Show - S01E01 - Episode.mkv")}
	if err := consumer.Observe(t.Context(), root, 3, first); err != nil {
		t.Fatal(err)
	}
	second := []scan.Observed{writeVideo(t, fsys, "example.show (2025)/S01E02-E03.mkv")}
	// S01E03 does not exist in the fixture, so the file covers one episode and is queued for the rest.
	if err := consumer.Observe(t.Context(), root, 3, second); err != nil {
		t.Fatal(err)
	}
	list, _ := seriesIn(t.Context(), opened, 3)
	if len(list) != 1 || list[0].Counts.Present != 2 {
		t.Errorf("one series, two episodes present: %+v", list)
	}
}

func TestGuessFolderReadsYearAndIDs(t *testing.T) {
	cases := map[string]tv.FolderGuess{
		"Example Show":                     {Title: "Example Show"},
		"Example Show (2010)":              {Title: "Example Show", Year: 2010},
		"Example Show (2010) {tvdb-123}":   {Title: "Example Show", Year: 2010, TVDBID: 123},
		"Example Show [tvdbid-77]":         {Title: "Example Show", TVDBID: 77},
		"Example Show {imdb-tt123} (2001)": {Title: "Example Show", Year: 2001, IMDbID: "tt123"},
		"Example Show [tmdbid-4455]":       {Title: "Example Show", TMDBID: 4455},
		"Example Show (2001) {tmdb-9}":     {Title: "Example Show", Year: 2001, TMDBID: 9},
		"Example Show [imdbid-tt0000042]":  {Title: "Example Show", IMDbID: "tt0000042"},
		"Example Show Season 3":            {Title: "Example Show"},
		"Example Show - Season 10":         {Title: "Example Show"},
		"Example Show (Season 2) (2010)":   {Title: "Example Show", Year: 2010},
		"Example Show - S03":               {Title: "Example Show"},
		"Example Show Complete Series":     {Title: "Example Show"},
		"Season 3":                         {Title: "Season 3"},
	}
	for name, want := range cases {
		if got := tv.GuessFolder(name); got != want {
			t.Errorf("%q: %+v, want %+v", name, got, want)
		}
	}
}

func TestIsVideoSkipsSamplesAndExtras(t *testing.T) {
	cases := map[string]bool{
		"Show/Season 1/Show - S01E01.mkv":          true,
		"Show/Season 1/Show - S01E01.srt":          false,
		"Show/Extras/Making of.mkv":                false,
		"Show/Season 1/show.s01e01-sample.mkv":     false,
		"Show/Season 1/Sample/clip.mkv":            false,
		"Show/Season 1/Sampler Platter S01E01.mkv": true,
	}
	for rel, want := range cases {
		if got := tv.IsVideo(rel); got != want {
			t.Errorf("%q: %v, want %v", rel, got, want)
		}
	}
}

// namedSkyhook searches to a fixed list and answers each id with its own series.
type namedSkyhook struct {
	shows []skyhook.Series
	// failing are the ids whose episode list cannot be read.
	failing map[int64]bool
	// gone are the ids the search still lists though the provider has no series under them.
	gone map[int64]bool
}

func (n namedSkyhook) Series(_ context.Context, id int64) (skyhook.Series, error) {
	if n.failing[id] {
		return skyhook.Series{}, errors.New("provider timed out")
	}
	for _, show := range n.shows {
		if show.TVDBID == id && !n.gone[id] {
			return show, nil
		}
	}
	return skyhook.Series{}, skyhook.ErrNotFound
}
func (n namedSkyhook) Search(context.Context, string) ([]skyhook.Series, error) {
	hits := make([]skyhook.Series, len(n.shows))
	for i, show := range n.shows {
		show.Episodes = nil
		hits[i] = show
	}
	return hits, nil
}

func showWith(id int64, title, aired string, episodes int) skyhook.Series {
	show := skyhook.Series{TVDBID: id, Title: title, FirstAired: aired, Status: "Ended"}
	for number := 1; number <= episodes; number++ {
		show.Episodes = append(show.Episodes, skyhook.Episode{TVDBID: id*100 + int64(number), SeasonNumber: 1, EpisodeNumber: number, Title: "Episode", AirDate: aired})
	}
	return show
}

func scanOne(t *testing.T, sky namedSkyhook, files ...string) []library.SeriesSummary {
	t.Helper()
	consumer, opened, fsys := newConsumer(t, sky)
	var batch []scan.Observed
	for _, rel := range files {
		batch = append(batch, writeVideo(t, fsys, rel))
	}
	if err := consumer.Observe(t.Context(), settings.RootFolder{ID: 1, Path: scanRoot, Online: true}, 3, batch); err != nil {
		t.Fatal(err)
	}
	list, err := seriesIn(t.Context(), opened, 3)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func TestScanSettlesATitleTheProvidersListTwiceByTheEpisodesTheFilesHave(t *testing.T) {
	list := scanOne(t, namedSkyhook{shows: []skyhook.Series{showWith(1, "Example Show", "2001-01-01", 3), showWith(2, "Example Show", "2004-01-01", 12)}},
		"Example Show/Season 1/Example Show - S01E05.mkv", "Example Show/Season 1/Example Show - S01E06.mkv", "Example Show/Season 1/Example Show - S01E09.mkv")
	if len(list) != 1 || list[0].Title != "Example Show" || list[0].Counts.Total != 12 {
		t.Fatalf("list = %+v, want the 12-episode series chosen by the numbers on disk", list)
	}
}

func TestScanTakesTheDisambiguatedTitleWhoseYearTheFolderGives(t *testing.T) {
	list := scanOne(t, namedSkyhook{shows: []skyhook.Series{showWith(1, "Example Show", "1990-01-01", 2), showWith(2, "Example Show (2014)", "2014-01-01", 2)}},
		"Example Show (2014)/Season 1/Example Show (2014) - S01E01.mkv")
	if len(list) != 1 || list[0].Title != "Example Show (2014)" {
		t.Fatalf("list = %+v, want the 2014 series", list)
	}
}

func TestScanLeavesATwiceListedTitleToAPersonWhenTheEpisodesDoNotDecide(t *testing.T) {
	list := scanOne(t, namedSkyhook{shows: []skyhook.Series{showWith(1, "Example Show", "2001-01-01", 12), showWith(2, "Example Show", "2004-01-01", 12)}},
		"Example Show/Season 1/Example Show - S01E01.mkv", "Example Show/Season 1/Example Show - S01E02.mkv")
	if len(list) != 0 {
		t.Fatalf("list = %+v, want nothing added: both series fit equally", list)
	}
}

func TestScanSettlesNamesakesTheEpisodesTieByEachSeasonsEpisodeCount(t *testing.T) {
	var files []string
	for number := 1; number <= 10; number++ {
		files = append(files, fmt.Sprintf("Example Show/Season 1/Example Show - S01E%02d.mkv", number))
	}
	list := scanOne(t, namedSkyhook{shows: []skyhook.Series{showWith(1, "Example Show", "2001-01-01", 12), showWith(2, "Example Show", "2004-01-01", 10)}}, files...)
	if len(list) != 1 || list[0].Counts.Total != 10 || list[0].Counts.Present != 10 {
		t.Fatalf("list = %+v, want the 10-episode series, whose season the folder holds whole", list)
	}
}

// RES-3: when the rival's episodes cannot be read the comparison is not decided, so nothing is picked on a guess.
func TestScanLeavesNamesakesToAPersonWhenARivalCannotBeRead(t *testing.T) {
	var files []string
	for number := 1; number <= 10; number++ {
		files = append(files, fmt.Sprintf("Example Show/Season 1/Example Show - S01E%02d.mkv", number))
	}
	list := scanOne(t, namedSkyhook{
		shows:   []skyhook.Series{showWith(1, "Example Show", "2001-01-01", 10), showWith(2, "Example Show", "2004-01-01", 12)},
		failing: map[int64]bool{2: true},
	}, files...)
	if len(list) != 0 {
		t.Fatalf("list = %+v, want nothing added: the other series could not be compared", list)
	}
}

func TestScanLeavesNamesakesToAPersonWhenBothSeasonCountsFit(t *testing.T) {
	var files []string
	for number := 1; number <= 10; number++ {
		files = append(files, fmt.Sprintf("Example Show/Season 1/Example Show - S01E%02d.mkv", number))
	}
	list := scanOne(t, namedSkyhook{shows: []skyhook.Series{showWith(1, "Example Show", "2001-01-01", 10), showWith(2, "Example Show", "2004-01-01", 10)}}, files...)
	if len(list) != 0 {
		t.Fatalf("list = %+v, want nothing added: both series hold ten episodes", list)
	}
}

func TestARescanPlacesFilesWaitingForReviewOnceTheProvidersKnowTheSeries(t *testing.T) {
	on := false
	consumer, opened, fsys := newConsumer(t, switchSkyhook{on: &on, series: fixtureSkyhook()})
	root := settings.RootFolder{ID: 1, Path: scanRoot, Online: true}
	batch := []scan.Observed{
		writeVideo(t, fsys, "Example Show/Season 1/Example Show - S01E01 - Episode.mkv"),
		writeVideo(t, fsys, "Example Show/Season 1/Example Show - S01E02 - Episode.mkv"),
	}
	if err := consumer.Observe(t.Context(), root, 3, batch); err != nil {
		t.Fatal(err)
	}
	unidentified := library.NewUnidentified(opened)
	if waiting, _ := unidentified.Count(t.Context()); waiting != 2 {
		t.Fatalf("waiting = %d, want both files queued", waiting)
	}
	// The identify-retry task rescans the waiting folders; the consumer sees the same files again.
	if err := consumer.Observe(t.Context(), root, 3, batch); err != nil {
		t.Fatal(err)
	}
	if waiting, _ := unidentified.Count(t.Context()); waiting != 2 {
		t.Errorf("waiting = %d after a rescan with the provider still off, want 2", waiting)
	}
	on = true
	if err := consumer.Observe(t.Context(), root, 3, batch); err != nil {
		t.Fatal(err)
	}
	if waiting, _ := unidentified.Count(t.Context()); waiting != 0 {
		t.Errorf("waiting = %d after the rescan, want the files placed", waiting)
	}
	if list, _ := seriesIn(t.Context(), opened, 3); len(list) != 1 || list[0].Counts.Present != 2 {
		t.Errorf("list = %+v, want the series with both episodes present", list)
	}
}

func TestScanNamesAFolderInAnotherLanguageByTheEpisodeNumbersOfItsFiles(t *testing.T) {
	var files []string
	for number := 1; number <= 10; number++ {
		files = append(files, fmt.Sprintf("Fremder Titel/Season 1/Fremder Titel - S01E%02d.mkv", number))
	}
	list := scanOne(t, namedSkyhook{shows: []skyhook.Series{showWith(1, "Alpha", "2001-01-01", 3), showWith(2, "The Foreign Title", "2004-01-01", 12)}}, files...)
	if len(list) != 1 || list[0].Title != "The Foreign Title" {
		t.Fatalf("list = %+v, want the series whose episodes the ten files fit", list)
	}
}

func TestScanDoesNotNameASmallFolderByNumbersAlone(t *testing.T) {
	list := scanOne(t, namedSkyhook{shows: []skyhook.Series{showWith(2, "The Foreign Title", "2004-01-01", 12)}},
		"Fremder Titel/Season 1/Fremder Titel - S01E01.mkv", "Fremder Titel/Season 1/Fremder Titel - S01E02.mkv")
	if len(list) != 0 {
		t.Fatalf("list = %+v, want nothing: two files are too little to name a series by", list)
	}
}

func titled(show skyhook.Series, names ...string) skyhook.Series {
	for i := range show.Episodes {
		show.Episodes[i].Title = names[i%len(names)]
	}
	return show
}

func TestScanBreaksATieBetweenTwoSeriesByTheEpisodeTitlesInTheFileNames(t *testing.T) {
	list := scanOne(t, namedSkyhook{shows: []skyhook.Series{
		titled(showWith(1, "Example Show", "1980-01-01", 12), "Old One", "Old Two", "Old Three"),
		titled(showWith(2, "Example Show", "2018-01-01", 12), "Pilot", "Second Chance", "Third Time"),
	}},
		"Example Show/Season 1/Example Show - S01E01 - Pilot.mkv", "Example Show/Season 1/Example Show - S01E02 - Second Chance.mkv",
		"Example Show/Season 1/Example Show - S01E03 - Third Time.mkv")
	if len(list) != 1 || list[0].Counts.Present != 3 {
		t.Fatalf("list = %+v, want one series with its three episodes", list)
	}
	if list[0].Year != 2018 {
		t.Errorf("year = %d, want the series whose episode titles the files carry", list[0].Year)
	}
}

func TestScanTakesASeriesWhoseFirstAiredYearIsOneOffTheFolders(t *testing.T) {
	list := scanOne(t, namedSkyhook{shows: []skyhook.Series{showWith(1, "Example Show (1998)", "1997-09-21", 3), showWith(2, "Example Show", "1969-02-08", 3)}},
		"Example Show (1998)/Season 1/Example Show (1998) - S01E01.mkv")
	if len(list) != 1 || list[0].Title != "Example Show (1998)" {
		t.Fatalf("list = %+v, want the series aired in 1997 for a 1998 folder", list)
	}
}

func TestScanDoesNotReadANumberInASeriesFolderNameAsAnEpisode(t *testing.T) {
	list := scanOne(t, namedSkyhook{shows: []skyhook.Series{showWith(1, "Opealw the Dofjm in 80 Saszulk", "2008-01-27", 3)}},
		"Opealw the Dofjm in 80 Saszulk/Season 1/Opealw the Dofjm in 80 Saszulk - S01E01 - Mexico.mkv")
	if len(list) != 1 || list[0].Title != "Opealw the Dofjm in 80 Saszulk" {
		t.Fatalf("list = %+v, want the series named by its whole folder", list)
	}
}

// switchedSkyhook searches until it is switched off, as a provider that no longer answers.
type switchedSkyhook struct {
	searchSkyhook
	off *bool
}

func (s switchedSkyhook) Search(ctx context.Context, term string) ([]skyhook.Series, error) {
	if *s.off {
		return nil, errors.New("provider down")
	}
	return s.searchSkyhook.Search(ctx, term)
}

func TestAnotherBatchOfAFolderIsPlacedOnTheSeriesItsFilesAlreadyHave(t *testing.T) {
	off := false
	consumer, opened, fsys := newConsumer(t, switchedSkyhook{searchSkyhook{series: fixtureSkyhook()}, &off})
	root := settings.RootFolder{ID: 1, Path: scanRoot, Online: true}
	if err := consumer.Observe(t.Context(), root, 3, []scan.Observed{writeVideo(t, fsys, "Example Show/Season 1/Example Show - S01E01 - Episode.mkv")}); err != nil {
		t.Fatal(err)
	}
	off = true
	if err := consumer.Observe(t.Context(), root, 3, []scan.Observed{writeVideo(t, fsys, "Example Show/Specials/Example Show - S00E01 - Recap.mkv")}); err != nil {
		t.Fatal(err)
	}
	waiting, err := library.NewUnidentified(opened).Count(t.Context())
	if err != nil || waiting != 0 {
		t.Errorf("waiting = %d, %v: the specials follow the folder's series", waiting, err)
	}
}

// A search index keeps deleted series: one the provider no longer has is no rival, where one that cannot be read is.
func TestScanPlacesATwiceListedTitleWhoseOtherListingIsGone(t *testing.T) {
	list := scanOne(t, namedSkyhook{
		shows: []skyhook.Series{showWith(1, "Example Show", "2001-01-01", 12), showWith(2, "Example Show", "2013-01-01", 12)},
		gone:  map[int64]bool{2: true},
	}, "Example Show/Season 1/Example Show - S01E01.mkv", "Example Show/Season 1/Example Show - S01E02.mkv")
	if len(list) != 1 || list[0].Counts.Total != 12 || list[0].Counts.Present != 2 {
		t.Fatalf("list = %+v, want the listing that still exists", list)
	}
}

// dating is a library that sets file dates, as a TV library does by default.
type dating struct{}

func (dating) Category(int64) (settings.Category, bool) {
	return settings.Category{TVMonitor: settings.TVMonitorExisting, FileManagement: settings.FileManagement{ChangeFileDate: settings.FileDateReleaseDate}}, true
}
func (dating) ProfileFor(_ settings.Category, fallback int64) int64 { return fallback }

func TestScanSetsAnEpisodesFileDateToItsAirDateWhereTheLibraryAsks(t *testing.T) {
	for _, tc := range []struct {
		name     string
		category scanCategories
		root     settings.RootFolder
		dated    bool
	}{
		{"asked", dating{}, settings.RootFolder{ID: 1, Path: scanRoot, Online: true, Writable: true}, true},
		{"not asked", choosing{policy: settings.TVMonitorExisting}, settings.RootFolder{ID: 1, Path: scanRoot, Online: true, Writable: true}, false},
		{"read-only root", dating{}, settings.RootFolder{ID: 1, Path: scanRoot, Online: true, Writable: true, ReadOnly: true}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			consumer, _, fsys := newConsumerIn(t, searchSkyhook{series: fixtureSkyhook()}, tc.category)
			rel := "Example Show/Season 1/Example Show - S01E01 - Episode.mkv"
			if err := consumer.Observe(t.Context(), tc.root, 3, []scan.Observed{writeVideo(t, fsys, rel)}); err != nil {
				t.Fatal(err)
			}
			info, err := fsys.Stat(path.Join(scanRoot, rel))
			if err != nil {
				t.Fatal(err)
			}
			if dated := info.ModTime.Equal(time.Date(2025, 1, 5, 0, 0, 0, 0, time.UTC)); dated != tc.dated {
				t.Errorf("modified %v, dated to the air day = %v, want %v", info.ModTime, dated, tc.dated)
			}
		})
	}
}
