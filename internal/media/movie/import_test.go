package movie_test

import (
	"context"
	"errors"
	"fmt"
	"math"
	"path"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/importing/placer"
	"github.com/makearr/Solarr/internal/media/movie"
	"github.com/makearr/Solarr/internal/metadata/tmdb"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

type oneRoot struct{ root settings.RootFolder }

func (o oneRoot) RootFolder(id int64) (settings.RootFolder, bool) { return o.root, id == o.root.ID }
func (oneRoot) RootStrategy(int64) string                         { return settings.RootStrategyMostFreeSpace }
func (o oneRoot) CategoryRoots() []settings.CategoryRoot {
	return []settings.CategoryRoot{{CategoryID: 3, RootFolderID: o.root.ID, AcceptsNew: true}}
}

type memoryAffinity map[string]int64

func (m memoryAffinity) PlacementAffinity(_ context.Context, _ int64, key string) (int64, bool, error) {
	id, ok := m[key]
	return id, ok, nil
}
func (memoryAffinity) PlacementCounts(context.Context, int64) (map[int64]int64, error) {
	return nil, nil
}
func (m memoryAffinity) SetPlacementAffinity(_ context.Context, _ int64, key string, root, _ int64) error {
	m[key] = root
	return nil
}

type noAcquisition struct{}

func (noAcquisition) Get(context.Context, int64) (library.Acquisition, error) {
	return library.Acquisition{}, nil
}

func newImporter(t *testing.T) (movie.Importer, *fsx.Mem, func(rel string) inspect.File, library.Identity) {
	t.Helper()
	return newImporterWithRoom(t, 1<<40)
}

// newImporterWithRoom is newImporter over a root with free bytes left.
func newImporterWithRoom(t *testing.T, free int64) (movie.Importer, *fsx.Mem, func(rel string) inspect.File, library.Identity) {
	t.Helper()
	importer, fsys, write, identity, _ := newImporterOver(t, free, noAcquisition{})
	return importer, fsys, write, identity
}

// newImporterOver is newImporterWithRoom whose downloads come from acquisitions, with the library's store.
func newImporterOver(t *testing.T, free int64, acquisitions batch.AcquisitionSource) (movie.Importer, *fsx.Mem, func(rel string) inspect.File, library.Identity, *store.Store) {
	t.Helper()
	return newImporterFrom(t, byTitle{movies: []tmdb.Movie{simpleMovie(603, "The Example Film", "1999-03-30")}}, free, acquisitions)
}

// newImporterFrom is newImporterOver over a chosen TMDB.
func newImporterFrom(t *testing.T, source movie.TMDBSource, free int64, acquisitions batch.AcquisitionSource) (movie.Importer, *fsx.Mem, func(rel string) inspect.File, library.Identity, *store.Store) {
	t.Helper()
	return newImporterIn(t, source, free, acquisitions, categories{})
}

// newImporterIn is newImporterFrom over a chosen library's settings.
func newImporterIn(t *testing.T, source movie.TMDBSource, free int64, acquisitions batch.AcquisitionSource, libraries categories) (movie.Importer, *fsx.Mem, func(rel string) inspect.File, library.Identity, *store.Store) {
	t.Helper()
	return newImporterTuned(t, source, free, acquisitions, libraries, func(*movie.ImporterConfig) {})
}

// newImporterTuned is newImporterIn with the importer's configuration changed by tune.
func newImporterTuned(t *testing.T, source movie.TMDBSource, free int64, acquisitions batch.AcquisitionSource, libraries categories, tune func(*movie.ImporterConfig)) (movie.Importer, *fsx.Mem, func(rel string) inspect.File, library.Identity, *store.Store) {
	t.Helper()
	service, opened := newService(t, source, nil)
	fake := clock.NewFakeAtEpoch()
	fake.Set(addNow)
	fsys := fsx.NewMem(fake)
	for _, dir := range []string{"/downloads", "/library"} {
		if err := fsys.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(rel string) inspect.File {
		abs := path.Join("/downloads", rel)
		_ = fsys.MkdirAll(path.Dir(abs), 0o755)
		file, err := fsys.Create(abs)
		if err != nil {
			t.Fatal(err)
		}
		content := []byte("film " + rel)
		_, _ = file.Write(content)
		_ = file.Close()
		return inspect.File{RelPath: rel, SizeBytes: int64(len(content)), Class: inspect.ClassMedia}
	}
	total := int64(1 << 40)
	identity := library.NewIdentity(opened)
	reader := library.NewSeriesReader(opened)
	config := movie.ImporterConfig{
		FS: fsys, Physical: library.NewPhysical(opened), Series: service.Series, Reader: reader, Identity: identity,
		Desired: library.NewDesired(opened), Acquisitions: acquisitions,
		Placer: placer.New(placer.Config{
			FS: fsys, Roots: oneRoot{settings.RootFolder{ID: 9, Path: "/library", Online: true, Writable: true, FreeBytes: &free, TotalBytes: &total}},
			Affinity: memoryAffinity{}, Identity: identity, Clock: fake,
		}),
		Resolver:   movie.Resolver{Service: service, Reader: reader, DefaultProfileID: 1, Categories: libraries},
		Matcher:    movie.Matcher{Resolver: movie.Resolver{Service: service, Reader: reader, DefaultProfileID: 1, Categories: libraries}, FS: fsys, Clock: fake},
		Categories: libraries, Clock: fake,
	}
	tune(&config)
	return movie.NewImporter(config), fsys, write, identity, opened
}

// grabbedFor is a download grabbed for one desired item.
type grabbedFor struct{ desiredItemID *int64 }

func (g grabbedFor) Get(context.Context, int64) (library.Acquisition, error) {
	return library.Acquisition{DesiredItemID: g.desiredItemID}, nil
}

// searchCounter counts the searches a resolution makes.
type searchCounter struct {
	byTitle
	searches *int
}

func (c searchCounter) SearchMovies(ctx context.Context, term string, year, page int) ([]tmdb.MovieHit, error) {
	*c.searches++
	return c.byTitle.SearchMovies(ctx, term, year, page)
}

// A download grabbed for a film is never looked up by its names: the provider is not asked.
func TestImportOfAGrabbedDownloadMakesNoProviderLookup(t *testing.T) {
	var searches int
	var itemID int64
	source := searchCounter{byTitle: byTitle{movies: []tmdb.Movie{simpleMovie(603, "The Example Film", "1999-03-30")}}, searches: &searches}
	importer, _, write, _, opened := newImporterFrom(t, source, 1<<40, grabbedFor{&itemID})
	first, err := importer.ImportBatch(t.Context(), batch.Request{SessionID: 1, CategoryID: 3, SourcePath: "/downloads", UnitIDs: []int64{5},
		Units: []inspect.Unit{{Directory: "The.Example.Film.1999.1080p", Media: []inspect.File{write("The.Example.Film.1999.1080p/film.mkv")}}}})
	if err != nil || first.Decisions[0].WorkID == nil || searches == 0 {
		t.Fatalf("first import = %+v, %v, searches %d; want the film found by a search", first.Decisions, err, searches)
	}
	items, err := library.NewDesired(opened).AlbumItemsForWork(t.Context(), *first.Decisions[0].WorkID)
	if err != nil || len(items) != 1 {
		t.Fatalf("items = %+v, %v", items, err)
	}
	itemID = items[0].ID
	before, acquisitionID := searches, int64(1)
	if _, err := importer.ImportBatch(t.Context(), batch.Request{SessionID: 2, CategoryID: 3, SourcePath: "/downloads", UnitIDs: []int64{6}, AcquisitionID: &acquisitionID,
		Units: []inspect.Unit{{Directory: "holiday", Media: []inspect.File{write("holiday/clip.mkv")}}}}); err != nil {
		t.Fatal(err)
	}
	if searches != before {
		t.Errorf("provider searches for a grabbed download = %d, want 0", searches-before)
	}
}

// A download is the film it was grabbed for, whatever its folder is called.
func TestImportOfADownloadGoesToTheFilmItWasGrabbedFor(t *testing.T) {
	var desiredItemID int64
	importer, _, write, _, opened := newImporterOver(t, 1<<40, grabbedFor{&desiredItemID})
	first, err := importer.ImportBatch(t.Context(), batch.Request{SessionID: 1, CategoryID: 3, SourcePath: "/downloads", UnitIDs: []int64{5},
		Units: []inspect.Unit{{Directory: "The.Example.Film.1999.1080p", Media: []inspect.File{write("The.Example.Film.1999.1080p/film.mkv")}}}})
	if err != nil || first.Decisions[0].WorkID == nil {
		t.Fatalf("first import = %+v, %v; want The Example Film placed", first.Decisions, err)
	}
	items, err := library.NewDesired(opened).AlbumItemsForWork(t.Context(), *first.Decisions[0].WorkID)
	if err != nil || len(items) != 1 {
		t.Fatalf("items = %+v, %v; want the film's one item", items, err)
	}
	desiredItemID = items[0].ID

	acquisitionID := int64(1)
	again, err := importer.ImportBatch(t.Context(), batch.Request{SessionID: 2, CategoryID: 3, SourcePath: "/downloads", UnitIDs: []int64{6}, AcquisitionID: &acquisitionID,
		Units: []inspect.Unit{{Directory: "holiday", Media: []inspect.File{write("holiday/clip.mkv")}}}})
	// Held already and not wanted better, so it adds nothing; unseeded, a folder named so is held for a person.
	if d := again.Decisions[0]; err != nil || d.Decision != library.UnitSkip || d.Reason != batch.ReasonNothingNew {
		t.Errorf("decision = %+v, %v; want the grabbed film's download skipped as nothing new", d, err)
	}
}

func TestImportPlacesTheBiggestFileUnderTheMovieFolderAndLeavesTheSample(t *testing.T) {
	importer, fsys, write, _ := newImporter(t)
	unit := inspect.Unit{Directory: "The.Example.Film.1999.1080p.BluRay.x264-GRP", Media: []inspect.File{
		write("The.Example.Film.1999.1080p.BluRay.x264-GRP/The.Example.Film.1999.1080p.BluRay.x264-GRP.mkv"),
		write("The.Example.Film.1999.1080p.BluRay.x264-GRP/sample.mkv"),
	}}
	result, err := importer.ImportBatch(t.Context(), batch.Request{
		SessionID: 1, CategoryID: 3, SourcePath: "/downloads", Units: []inspect.Unit{unit}, UnitIDs: []int64{5},
	})
	if err != nil {
		t.Fatal(err)
	}
	decision := result.Decisions[0]
	if decision.Decision != library.UnitCommit || decision.WorkID == nil {
		t.Fatalf("decision = %+v, want a commit to The Example Film", decision)
	}
	if placement := result.Placements[0]; placement == nil || len(placement.MediaObjectIDs) != 1 {
		t.Fatalf("placement = %+v, want the one film file", result.Placements[0])
	}
	if _, err := fsys.Stat("/library/The Example Film (1999)/The Example Film (1999).mkv"); err != nil {
		t.Errorf("film not placed under its movie folder: %v", err)
	}

	again, err := importer.ImportBatch(t.Context(), batch.Request{
		SessionID: 1, CategoryID: 3, SourcePath: "/downloads", Units: []inspect.Unit{unit}, UnitIDs: []int64{6},
	})
	if d := again.Decisions[0]; err != nil || again.Placements[0] != nil || d.Decision != library.UnitSkip || d.Reason != batch.ReasonNothingNew || d.WorkID != nil {
		t.Errorf("a second import of a film already held places nothing and is skipped: %+v, %v", d, err)
	}
}

// A full root is the library's failure, not the release's: decided, placed nowhere, the film kept for the retry.
func TestImportOfAFilmNoRootCanTakeWaitsForRoom(t *testing.T) {
	importer, _, write, _ := newImporterWithRoom(t, 0)
	unit := inspect.Unit{Directory: "The.Example.Film.1999.1080p.BluRay.x264-GRP", Media: []inspect.File{
		write("The.Example.Film.1999.1080p.BluRay.x264-GRP/The.Example.Film.1999.1080p.BluRay.x264-GRP.mkv"),
	}}
	result, err := importer.ImportBatch(t.Context(), batch.Request{
		SessionID: 1, CategoryID: 3, SourcePath: "/downloads", Units: []inspect.Unit{unit}, UnitIDs: []int64{5},
	})
	if err != nil {
		t.Fatal(err)
	}
	d := result.Decisions[0]
	if d.Decision != library.UnitCommit || d.WorkID != nil || result.Placements[0] != nil {
		t.Fatalf("decision = %+v, want COMMIT and unplaced", d)
	}
	if candidates, err := library.UnitCandidates(d.CandidatesJSON); err != nil || len(candidates) != 1 ||
		candidates[0].Strategy != batch.StrategyResolved || candidates[0].WorkID == nil {
		t.Errorf("candidates = %+v, %v; want the resolved film", candidates, err)
	}
}

func TestImportQueuesAFolderItCannotNameAFilm(t *testing.T) {
	importer, _, write, _ := newImporter(t)
	unit := inspect.Unit{Directory: "holiday", Media: []inspect.File{write("holiday/clip.mkv")}}
	result, err := importer.ImportBatch(t.Context(), batch.Request{
		SessionID: 1, CategoryID: 3, SourcePath: "/downloads", Units: []inspect.Unit{unit}, UnitIDs: []int64{7},
	})
	if err != nil || result.Decisions[0].Decision != library.UnitQueue || result.Placements[0] != nil {
		t.Errorf("decision = %+v, %v; want the unit held for a person", result.Decisions[0], err)
	}
}

// twoRoots is a library over roots 9 and 10.
type twoRoots struct{}

func (twoRoots) RootFolder(id int64) (settings.RootFolder, bool) {
	free := int64(1 << 40)
	return settings.RootFolder{ID: id, Path: fmt.Sprintf("/library%d", id), Online: true, Writable: true, FreeBytes: &free, TotalBytes: &free},
		id == 9 || id == 10
}
func (twoRoots) RootStrategy(int64) string { return settings.RootStrategyMostFreeSpace }
func (twoRoots) CategoryRoots() []settings.CategoryRoot {
	return []settings.CategoryRoot{{CategoryID: 3, RootFolderID: 9, AcceptsNew: true}, {CategoryID: 3, RootFolderID: 10, AcceptsNew: true}}
}

// A work's next file goes where its files are, not where an affinity recorded before a move says (Sonarr's Edit ->
// root folder moves the files; the next episode must follow them).
func TestChooseRootFollowsTheWorksFilesOverAStaleAffinity(t *testing.T) {
	importer, _, write, identity := newImporter(t)
	unit := inspect.Unit{Directory: "The.Example.Film.1999.1080p", Media: []inspect.File{write("The.Example.Film.1999.1080p/film.mkv")}}
	result, err := importer.ImportBatch(t.Context(), batch.Request{
		SessionID: 1, CategoryID: 3, SourcePath: "/downloads", Units: []inspect.Unit{unit}, UnitIDs: []int64{5},
	})
	if err != nil || result.Decisions[0].WorkID == nil {
		t.Fatalf("import: %+v, %v", result.Decisions, err)
	}
	stale := memoryAffinity{"movie:the example film:1999": 10}
	chooser := placer.New(placer.Config{Roots: twoRoots{}, Affinity: stale, Identity: identity, Clock: clock.NewFakeAtEpoch()})
	root, err := chooser.ChooseRoot(t.Context(), 3, *result.Decisions[0].WorkID, "movie:the example film:1999", 1)
	if err != nil {
		t.Fatalf("ChooseRoot: %v", err)
	}
	if root.ID != 9 || stale["movie:the example film:1999"] != 9 {
		t.Errorf("chose root %d, affinity now %d; want 9, where the film's file is", root.ID, stale["movie:the example film:1999"])
	}
}

// A store error at any step after the file was placed must take back the placed file and its rows.
func TestImportTakesBackFileAndRowsWhenALaterStepFails(t *testing.T) {
	for _, step := range []struct{ name, table string }{
		{"registering the file", "library_path"},
		{"attaching the file to the film", "work_file"},
	} {
		t.Run(step.name, func(t *testing.T) {
			importer, fsys, write, _, opened := newImporterOver(t, 1<<40, noAcquisition{})
			unit := inspect.Unit{Directory: "The.Example.Film.1999.1080p", Media: []inspect.File{write("The.Example.Film.1999.1080p/film.mkv")}}
			if _, err := opened.WriteDB().ExecContext(t.Context(),
				`CREATE TRIGGER refuse BEFORE INSERT ON `+step.table+` BEGIN SELECT RAISE(ABORT, 'injected'); END`); err != nil {
				t.Fatalf("create trigger: %v", err)
			}

			_, _ = importer.ImportBatch(t.Context(), batch.Request{SessionID: 1, CategoryID: 3, SourcePath: "/downloads", Units: []inspect.Unit{unit}, UnitIDs: []int64{5}})
			for _, table := range []string{"library_path", "media_object", "work"} {
				var rows int
				if err := opened.Read().QueryRowContext(t.Context(), "SELECT COUNT(*) FROM "+table).Scan(&rows); err != nil || rows != 0 {
					t.Errorf("%s rows = %d (%v), want 0 after the take-back, the film the import added included", table, rows, err)
				}
			}
			if entries, _ := fsys.ReadDir("/library/The Example Film (1999)"); len(entries) != 0 {
				t.Errorf("film folder holds %v, want no placed file", entries)
			}
		})
	}
}

// A number beyond next year is not the year, so the film's own year in the name still counts.
func TestImportDoesNotTakeAFutureLookingNumberForTheYear(t *testing.T) {
	importer, _, write, _ := newImporter(t)
	unit := inspect.Unit{Directory: "The.Example.Film.1999.2049.1080p", Media: []inspect.File{write("The.Example.Film.1999.2049.1080p/film.mkv")}}
	result, err := importer.ImportBatch(t.Context(), batch.Request{
		SessionID: 1, CategoryID: 3, SourcePath: "/downloads", Units: []inspect.Unit{unit}, UnitIDs: []int64{5},
	})
	if err != nil || result.Decisions[0].WorkID == nil || result.Placements[0] == nil {
		t.Errorf("decision = %+v, %v; want The Example Film placed", result.Decisions[0], err)
	}
}

// A download grabbed for a film is another one only when its own file names that film, by title and year, and nothing in
// it names the wanted one; every doubt leaves it with the wanted film.
func TestImportOfAGrabbedDownloadThatIsAnotherFilm(t *testing.T) {
	const wanted, other = "The Example Film", "The Invented Voyage"
	for name, test := range map[string]struct {
		files []string
		nfo   string
		want  string
		// unasked says the name alone settles it, without a provider search.
		unasked bool
	}{
		"another film":                  {files: []string{"The.Invented.Voyage.2011.1080p.BluRay-GRP/The.Invented.Voyage.2011.1080p.BluRay-GRP.mkv"}, want: other},
		"the wanted film":               {files: []string{"The.Example.Film.1999.1080p-GRP/The.Example.Film.1999.1080p-GRP.mkv"}, want: wanted, unasked: true},
		"the wanted film, a year apart": {files: []string{"The.Example.Film.2000.1080p-GRP/The.Example.Film.2000.1080p-GRP.mkv"}, want: wanted, unasked: true},
		"a scrambled name":              {files: []string{"x8f3a9/x8f3a9.mkv"}, want: wanted, unasked: true},
		"no year":                       {files: []string{"The.Invented.Voyage/The.Invented.Voyage.mkv"}, want: wanted, unasked: true},
		"another film, a year apart":    {files: []string{"The.Invented.Voyage.2012.1080p-GRP/The.Invented.Voyage.2012.1080p-GRP.mkv"}, want: wanted},
		"a film nobody knows":           {files: []string{"Unheard.Of.2005.1080p-GRP/Unheard.Of.2005.1080p-GRP.mkv"}, want: wanted},
		"an nfo naming the wanted film": {files: []string{"The.Invented.Voyage.2011.1080p-GRP/The.Invented.Voyage.2011.1080p-GRP.mkv"}, nfo: "https://www.themoviedb.org/movie/603", want: wanted},
		"a pack with the wanted film": {files: []string{
			"The.Invented.Voyage.2011.1080p-GRP/The.Invented.Voyage.2011.1080p-GRP.mkv", "The.Example.Film.1999.1080p-GRP/The.Example.Film.1999.1080p-GRP.mkv",
		}, want: wanted},
	} {
		t.Run(name, func(t *testing.T) {
			var itemID int64
			var searches int
			source := searchCounter{searches: &searches, byTitle: byTitle{movies: []tmdb.Movie{
				simpleMovie(603, wanted, "1999-03-30"), simpleMovie(700, other, "2011-05-01"), simpleMovie(701, wanted, "2000-06-01"),
			}}}
			importer, fsys, write, _, opened := newImporterFrom(t, source, 1<<40, grabbedFor{&itemID})
			service := movie.Service{
				TMDB: source, Series: library.NewSeries(opened), Reader: library.NewSeriesReader(opened), Desired: library.NewDesired(opened),
				Franchises: library.NewFranchises(opened), Exclusions: library.NewExclusions(opened), Clock: clock.NewFakeAtEpoch(),
			}
			added, err := service.Add(t.Context(), movie.AddRequest{IDs: movie.IDs{TMDB: 603}, CategoryID: 3, ProfileID: 1, Monitor: movie.MonitorMovieOnly})
			if err != nil {
				t.Fatal(err)
			}
			pinProfile(t, opened, added.WorkID, 1)
			itemID = added.ItemID
			acquisitionID := int64(1)
			request := batch.Request{SessionID: 1, CategoryID: 3, SourcePath: "/downloads", AcquisitionID: &acquisitionID}
			for index, file := range test.files {
				request.UnitIDs = append(request.UnitIDs, int64(index+5))
				request.Units = append(request.Units, inspect.Unit{Directory: path.Dir(file), Media: []inspect.File{write(file)}})
			}
			if test.nfo != "" {
				nfo, err := fsys.Create(path.Join("/downloads", path.Dir(test.files[0]), "movie.nfo"))
				if err != nil {
					t.Fatal(err)
				}
				_, _ = nfo.Write([]byte(test.nfo))
				_ = nfo.Close()
			}
			result, err := importer.ImportBatch(t.Context(), request)
			if err != nil {
				t.Fatal(err)
			}
			if test.unasked && searches != 0 {
				t.Errorf("provider searches = %d, want none", searches)
			}
			var got []string
			for _, placement := range result.Placements {
				if placement == nil {
					continue
				}
				detail, err := library.NewWorks(opened).Detail(t.Context(), placement.WorkID)
				if err != nil {
					t.Fatal(err)
				}
				got = append(got, detail.Work.CanonicalTitle)
			}
			if !slices.Equal(got, []string{test.want}) {
				t.Errorf("placed %v, want %q alone; decisions %+v", got, test.want, result.Decisions)
			}
		})
	}
}

// A download grabbed for a wanted film holds the film and an extra folder that sorts first: the film is the one placed,
// and the extra adds nothing, not the other way round (TRACK-15).
func TestImportOfAGrabbedDownloadPlacesItsLargestFolderBeforeAnExtra(t *testing.T) {
	var desiredItemID int64
	importer, _, write, _, opened := newImporterOver(t, 1<<40, grabbedFor{&desiredItemID})
	service := movie.Service{
		TMDB: byTitle{movies: []tmdb.Movie{simpleMovie(603, "The Example Film", "1999-03-30")}}, Series: library.NewSeries(opened),
		Reader: library.NewSeriesReader(opened), Desired: library.NewDesired(opened), Franchises: library.NewFranchises(opened),
		Exclusions: library.NewExclusions(opened), Clock: clock.NewFakeAtEpoch(),
	}
	added, err := service.Add(t.Context(), movie.AddRequest{IDs: movie.IDs{TMDB: 603}, CategoryID: 3, ProfileID: 1, Monitor: movie.MonitorMovieOnly})
	pinProfile(t, opened, added.WorkID, 1)
	if err != nil || !added.Created {
		t.Fatalf("Add = %+v, %v", added, err)
	}
	desiredItemID = added.ItemID

	extra := write("Behind.The.Scenes/featurette.mkv")
	extra.SizeBytes = 10
	film := write("The.Example.Film.1999.1080p/film.mkv")
	film.SizeBytes = 5000
	acquisitionID := int64(1)
	result, err := importer.ImportBatch(t.Context(), batch.Request{
		SessionID: 1, CategoryID: 3, SourcePath: "/downloads", UnitIDs: []int64{5, 6}, AcquisitionID: &acquisitionID,
		Units: []inspect.Unit{{Directory: "Behind.The.Scenes", Media: []inspect.File{extra}}, {Directory: "The.Example.Film.1999.1080p", Media: []inspect.File{film}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if extraDecision := result.Decisions[0]; extraDecision.Decision != library.UnitSkip || result.Placements[0] != nil {
		t.Errorf("extra = %+v, placement %+v; want it skipped as nothing new", extraDecision, result.Placements[0])
	}
	if filmDecision := result.Decisions[1]; filmDecision.Decision != library.UnitCommit || result.Placements[1] == nil || filmDecision.WorkID == nil || *filmDecision.WorkID != added.WorkID {
		t.Errorf("film = %+v, placement %+v; want it placed as the wanted film", filmDecision, result.Placements[1])
	}
}

// brokenAcquisition fails every read, as a database error would.
type brokenAcquisition struct{}

func (brokenAcquisition) Get(context.Context, int64) (library.Acquisition, error) {
	return library.Acquisition{}, errors.New("database busy")
}

// A failed read of a tracked download's target must not turn it into a download identified by its content.
func TestImportOfATrackedDownloadWhoseTargetCannotBeReadFailsBeforePlacing(t *testing.T) {
	importer, fsys, write, _, _ := newImporterOver(t, 1<<40, brokenAcquisition{})
	acquisitionID := int64(1)
	result, err := importer.ImportBatch(t.Context(), batch.Request{SessionID: 1, CategoryID: 3, SourcePath: "/downloads", UnitIDs: []int64{5}, AcquisitionID: &acquisitionID,
		Units: []inspect.Unit{{Directory: "The.Example.Film.1999.1080p", Media: []inspect.File{write("The.Example.Film.1999.1080p/film.mkv")}}}})
	if err == nil {
		t.Fatalf("ImportBatch = %+v, nil; want the read failure", result.Decisions)
	}
	if _, statErr := fsys.Lstat("/library/The Example Film (1999)"); statErr == nil {
		t.Error("the unit was placed despite the failed lookup")
	}
}

// A second opinion raises the request's threshold: a loose match (a year off by one) is then neither added nor placed, and
// the decision says how sure the importer is of what it holds instead.
func TestImportAtARaisedThresholdHoldsALooseMatch(t *testing.T) {
	for _, c := range []struct {
		name      string
		threshold float64
		want      library.UnitDecision
		placed    bool
	}{
		{"the session's", 0.9, library.UnitDecision{UnitID: 5, Decision: library.UnitCommit, Confidence: 1}, true},
		{"a second opinion's", math.Nextafter(0.9, 1), library.UnitDecision{UnitID: 5, Decision: library.UnitQueue, Confidence: 0.85, Reason: "no suggestion is sure enough"}, false},
	} {
		importer, _, write, _ := newImporter(t)
		unit := inspect.Unit{Directory: "The.Example.Film.1998.1080p", Media: []inspect.File{write("The.Example.Film.1998.1080p/The.Example.Film.1998.1080p.mkv")}}
		result, err := importer.ImportBatch(t.Context(), batch.Request{
			SessionID: 1, CategoryID: 3, SourcePath: "/downloads", Units: []inspect.Unit{unit}, UnitIDs: []int64{5}, Threshold: c.threshold,
		})
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		got := result.Decisions[0]
		got.WorkID, got.CandidatesJSON = nil, ""
		if got != c.want || (result.Placements[0] != nil) != c.placed {
			t.Errorf("%s: decision = %+v, placed %v; want %+v, placed %v", c.name, result.Decisions[0], result.Placements[0] != nil, c.want, c.placed)
		}
	}
}

// With "Change File Date" on, the placed file takes the film's release date; off, it keeps the time it was placed.
func TestImportChangesTheFileDateToTheReleaseDateWhenTheLibraryAsks(t *testing.T) {
	for _, check := range []struct {
		setting settings.ChangeFileDate
		want    time.Time
	}{
		{settings.FileDateReleaseDate, time.Date(1999, 3, 30, 0, 0, 0, 0, time.UTC)},
		{settings.FileDateNone, addNow},
	} {
		importer, fsys, write, _, _ := newImporterIn(t, byTitle{movies: []tmdb.Movie{simpleMovie(603, "The Example Film", "1999-03-30")}}, 1<<40, noAcquisition{}, categories{fileDate: check.setting})
		unit := inspect.Unit{Directory: "The.Example.Film.1999.1080p.BluRay.x264-GRP", Media: []inspect.File{
			write("The.Example.Film.1999.1080p.BluRay.x264-GRP/The.Example.Film.1999.1080p.BluRay.x264-GRP.mkv"),
		}}
		if _, err := importer.ImportBatch(t.Context(), batch.Request{SessionID: 1, CategoryID: 3, SourcePath: "/downloads", Units: []inspect.Unit{unit}, UnitIDs: []int64{5}}); err != nil {
			t.Fatal(err)
		}
		info, err := fsys.Stat("/library/The Example Film (1999)/The Example Film (1999).mkv")
		if err != nil {
			t.Fatal(err)
		}
		if got := info.ModTime; !got.Equal(check.want) {
			t.Errorf("change file date %q: modified %v, want %v", check.setting, got, check.want)
		}
	}
}

// A preview changes nothing: the unit waits for a person with the film it names as a candidate, and no work is added until
// the person commits it.
func TestPreviewOfAnUnknownFolderAddsNoFilm(t *testing.T) {
	importer, _, write, _, opened := newImporterOver(t, 1<<40, nil)
	unit := inspect.Unit{Directory: "The.Example.Film.1999.1080p", Media: []inspect.File{write("The.Example.Film.1999.1080p/film.mkv")}}
	result, err := importer.ImportBatch(t.Context(), batch.Request{SessionID: 1, CategoryID: 3, SourcePath: "/downloads", Units: []inspect.Unit{unit}, UnitIDs: []int64{5}, Preview: true})
	if err != nil {
		t.Fatal(err)
	}
	decision := result.Decisions[0]
	if decision.Decision != library.UnitQueue || decision.Reason != batch.ReasonPreview || decision.WorkID != nil || !strings.Contains(decision.CandidatesJSON, "603") || !strings.Contains(decision.CandidatesJSON, `"title":"The Example Film"`) {
		t.Errorf("decision = %+v, want held with the film as a candidate and no work", decision)
	}
	if _, held, err := library.NewSeries(opened).WorkByProviderID(t.Context(), movie.MediaType, movie.ProviderTMDB, "603"); err != nil || held {
		t.Errorf("held = %v, %v: the preview added the film", held, err)
	}
}

// A film the import added is the import's to take back on revert.
func TestImportRecordsThatItCreatedTheFilmItAdded(t *testing.T) {
	importer, _, write, _ := newImporter(t)
	place := func(session int64, folder string) *library.Placement {
		result, err := importer.ImportBatch(t.Context(), batch.Request{SessionID: session, CategoryID: 3, SourcePath: "/downloads", UnitIDs: []int64{session},
			Units: []inspect.Unit{{Directory: folder, Media: []inspect.File{write(folder + "/film.mkv")}}}})
		if err != nil || result.Placements[0] == nil {
			t.Fatalf("import of %s = %+v, %v; want it placed", folder, result.Decisions, err)
		}
		return result.Placements[0]
	}
	if first := place(1, "The.Example.Film.1999.1080p.BluRay.x264-GRP"); !first.WorkCreated {
		t.Errorf("first import placement = %+v, want WorkCreated", first)
	}
}

// A film a person names for a held unit is the commit's to take back too, and a film nothing was placed into is released.
func TestCommitHeldRecordsThatItCreatedTheFilmAPersonNamed(t *testing.T) {
	importer, _, write, _ := newImporter(t)
	folder := "Some.Folder"
	file := write(folder + "/film.mkv")
	request := batch.HeldRequest{SessionID: 1, CategoryID: 3, SourcePath: "/downloads", As: &batch.Named{Provider: movie.ProviderTMDB, ExternalID: "603"},
		Unit: inspect.Unit{Directory: folder, Media: []inspect.File{file}}}
	placed, err := importer.CommitHeld(t.Context(), request)
	if err != nil || !placed.WorkCreated {
		t.Fatalf("held commit = %+v, %v; want a placement with WorkCreated", placed, err)
	}
	again, err := importer.CommitHeld(t.Context(), batch.HeldRequest{SessionID: 2, CategoryID: 3, SourcePath: "/downloads", WorkID: placed.WorkID,
		Unit: inspect.Unit{Directory: folder, Media: []inspect.File{file}}})
	if err == nil && again.WorkCreated {
		t.Errorf("a commit into a film that was already held claims it created it: %+v", again)
	}
}

// A film the library holds without a wanted item gets one with the file, unwanted and under the library's profile.
func TestCommitHeldGivesAFilmWithoutAWantedItemOne(t *testing.T) {
	importer, fsys, write, _, opened := newImporterOver(t, 1<<30, nil)
	folder := "Some.Folder"
	request := batch.HeldRequest{SessionID: 1, CategoryID: 3, SourcePath: "/downloads", As: &batch.Named{Provider: movie.ProviderTMDB, ExternalID: "603"},
		Unit: inspect.Unit{Directory: folder, Media: []inspect.File{write(folder + "/film.mkv")}}}
	placed, err := importer.CommitHeld(t.Context(), request)
	if err != nil || placed.ItemID != 0 {
		t.Fatalf("first commit = %+v, %v; a film with its item gets no second one", placed, err)
	}
	for _, statement := range []string{"DELETE FROM desired_item", "DELETE FROM work_file", "DELETE FROM library_path"} {
		if _, err := opened.WriteDB().ExecContext(t.Context(), statement); err != nil {
			t.Fatal(err)
		}
	}
	if err := fsys.Remove("/library/The Example Film (1999)/The Example Film (1999).mkv"); err != nil {
		t.Fatal(err)
	}
	other := "Other.Folder"
	again, err := importer.CommitHeld(t.Context(), batch.HeldRequest{SessionID: 2, CategoryID: 3, SourcePath: "/downloads", WorkID: placed.WorkID,
		Unit: inspect.Unit{Directory: other, Media: []inspect.File{write(other + "/film.mkv")}}})
	if err != nil {
		t.Fatalf("commit into a film without an item: %v", err)
	}
	var id, category, profile, monitored, files int64
	row := opened.Read().QueryRowContext(t.Context(), `SELECT d.id, d.category_id, d.profile_id, d.monitored,
		(SELECT COUNT(*) FROM desired_item_file f WHERE f.desired_item_id = d.id) FROM desired_item d WHERE d.work_id = ?`, placed.WorkID)
	if err := row.Scan(&id, &category, &profile, &monitored, &files); err != nil {
		t.Fatal(err)
	}
	if got, want := [5]int64{again.ItemID, category, profile, monitored, files}, [5]int64{id, 3, 4, 0, 1}; got != want {
		t.Errorf("item created, category, profile, monitored, files = %v, want %v", got, want)
	}
}
