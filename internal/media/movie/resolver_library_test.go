package movie_test

import (
	"context"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/parsemovie"
	"github.com/makearr/Solarr/internal/media/movie"
	"github.com/makearr/Solarr/internal/metadata/tmdb"
)

func TestAnAliasThatIsPartOfAnotherFilmsTitleDoesNotPlaceAFolderInTheLibrary(t *testing.T) {
	example := theExample()
	example.Title, example.ReleaseDate = "Zuuzxopva nen Hife's Saxewtvei", "2022-11-09"
	service, opened := newService(t, fakeTMDB{configured: true, movie: example}, nil)
	added, err := service.Add(t.Context(), movie.AddRequest{IDs: movie.IDs{TMDB: 603}, CategoryID: 5, ProfileID: 1, Monitor: movie.MonitorNone})
	if err != nil {
		t.Fatal(err)
	}
	pinProfile(t, opened, added.WorkID, 1)
	year := int64(2022)
	if _, err := service.Series.Upsert(t.Context(), addNow, library.SeriesWrite{
		Work: library.WorkIdentity{MediaType: movie.MediaType, CanonicalTitle: example.Title, SortTitle: "zuuzxopva nen hife's saxewtvei"}, Year: &year,
		IDs: []library.ExternalIDWrite{{Provider: movie.ProviderTMDB, ExternalID: "603"}}, Aliases: []string{"Saxewtvei", "Pinocho"}, AliasSource: "test",
	}); err != nil {
		t.Fatal(err)
	}
	resolver := movie.Resolver{Service: service, Reader: library.NewSeriesReader(opened), DefaultProfileID: 1, Categories: categories{}}
	if id, _ := resolveAdded(t, resolver, 5, parsemovie.Info{Title: "Saxewtvei", Year: 2022}, movie.IDs{}); id == added.WorkID {
		t.Errorf("the folder \"Saxewtvei (2022)\" was placed on work %d through its short alias", id)
	}
	if id, _ := resolveAdded(t, resolver, 5, parsemovie.Info{Title: "Pinocho", Year: 2022}, movie.IDs{}); id != added.WorkID {
		t.Errorf("a translated alias places the folder: %d, want %d", id, added.WorkID)
	}
}

func TestAYearOffByOneIsPlacedAtTheDefaultThresholdAndHeldAboveIt(t *testing.T) {
	service, opened := newService(t, fakeTMDB{configured: true, movie: theExample()}, nil)
	info := parsemovie.Info{Title: "The Example Film", Year: 1998}
	// Held first: once added, the film is found in the library at any threshold.
	for _, c := range []struct {
		name      string
		threshold func() float64
		placed    bool
	}{
		{"0.95", func() float64 { return 0.95 }, false},
		{"0.90", func() float64 { return 0.9 }, true},
	} {
		resolver := movie.Resolver{Service: service, Reader: library.NewSeriesReader(opened), DefaultProfileID: 1, Categories: categories{}, Threshold: c.threshold}
		if id, _ := resolveAdded(t, resolver, 5, info, movie.IDs{}); (id > 0) != c.placed {
			t.Errorf("threshold %s: work %d, placed %v; want placed %v", c.name, id, id > 0, c.placed)
		}
	}
}

func TestAFolderNameLongerThanTheProvidersTitleIsFoundByItsTrailingWords(t *testing.T) {
	example := theExample()
	example.Title, example.ReleaseDate = "Night of the Living Pharmacists", "2014-08-01"
	service, opened := newService(t, shortQueriesOnly{fakeTMDB{configured: true, movie: example}}, nil)
	resolver := movie.Resolver{Service: service, Reader: library.NewSeriesReader(opened), DefaultProfileID: 1, Categories: categories{}}
	if id, _ := resolveAdded(t, resolver, 5, parsemovie.Info{Title: "Phineas and Ferb Night of the Living Pharmacists", Year: 2014}, movie.IDs{}); id <= 0 {
		t.Errorf("work = %d, want the film placed through the folder name's trailing words", id)
	}
}

// shortQueriesOnly finds nothing for a long query, as a provider does for a title it holds in fewer words.
type shortQueriesOnly struct{ fakeTMDB }

func (f shortQueriesOnly) SearchMovies(ctx context.Context, query string, year, page int) ([]tmdb.MovieHit, error) {
	if len(strings.Fields(query)) > 6 {
		return nil, nil
	}
	return f.fakeTMDB.SearchMovies(ctx, query, year, page)
}

// Two films of one title, a short and a feature: the file's length says which it is, and neither when both are far off.
func TestTheFilesLengthSettlesFilmsOfOneTitle(t *testing.T) {
	for _, c := range []struct {
		name     string
		duration int
		want     string
	}{
		{"a feature's length", 83 * 60, "2"},
		{"a short's length", 12 * 60, "1"},
		{"neither's length", 200 * 60, ""},
		{"not probed: the near hit ranks first, so a person chooses", 0, ""},
	} {
		service, opened := newService(t, twins{fakeTMDB{configured: true, movie: theExample()}}, nil)
		resolver := movie.Resolver{Service: service, Reader: library.NewSeriesReader(opened), DefaultProfileID: 1, Categories: categories{}}
		id, candidates := resolveAdded(t, resolver, 5, parsemovie.Info{Title: "Twin Theory", Year: 2007, DurationSec: c.duration}, movie.IDs{})
		if c.want == "" {
			if id != 0 || len(candidates) != 2 {
				t.Errorf("%s: work %d with %d candidates, want both left to a person", c.name, id, len(candidates))
			}
			continue
		}
		held, found, err := service.Series.WorkByProviderID(t.Context(), movie.MediaType, movie.ProviderTMDB, c.want)
		if err != nil || !found || held != id {
			t.Errorf("%s: work %d, want the film %s (work %d, held %v, %v)", c.name, id, c.want, held, found, err)
		}
	}
}

// twins lists a twelve-minute short of the folder's year and a feature of the year after under one title.
type twins struct{ fakeTMDB }

func (twins) SearchMovies(context.Context, string, int, int) ([]tmdb.MovieHit, error) {
	return []tmdb.MovieHit{{ID: 2, Title: "Twin Theory", ReleaseDate: "2008-04-11"}, {ID: 1, Title: "Twin Theory", ReleaseDate: "2007-06-29"}}, nil
}

func (f twins) Movie(_ context.Context, id int64) (tmdb.Movie, error) {
	film := f.movie
	film.ID, film.IMDbID, film.Title, film.Collection = id, "", "Twin Theory", nil
	film.ReleaseDate, film.Runtime = "2007-06-29", 12
	if id == 2 {
		film.ReleaseDate, film.Runtime = "2008-04-11", 87
	}
	return film, nil
}

// resolveAdded is Resolve followed by ENSURE: the film the folder is, added when the library did not hold it.
func resolveAdded(t *testing.T, resolver movie.Resolver, categoryID int64, info parsemovie.Info, named movie.IDs) (int64, []model.Identification) {
	t.Helper()
	id, external, candidates := resolver.Resolve(t.Context(), categoryID, info, named)
	if external != nil {
		added, _, err := resolver.EnsureWork(t.Context(), categoryID, *external, "")
		if err != nil {
			t.Fatal(err)
		}
		id = added
	}
	return id, candidates
}

// A film no provider knows is Review-only: identifying it names no work and no local identity (only books, audiobooks,
// comics and music keep an unverified work).
func TestAFilmNoProviderKnowsHasNoIdentityToKeep(t *testing.T) {
	service, opened := newService(t, byTitle{}, nil)
	resolver := movie.Resolver{Service: service, Reader: library.NewSeriesReader(opened), DefaultProfileID: 1, Categories: categories{}}
	id, external, _ := resolver.Resolve(t.Context(), 5, parsemovie.Info{Title: "A Film Nobody Lists", Year: 2003}, movie.IDs{})
	if id != 0 || external != nil {
		t.Errorf("work %d, identity %+v; want neither", id, external)
	}
}

func TestAFolderThatWritesAHeldFilmsTitleDifferentlyIsFoundInTheLibrary(t *testing.T) {
	example := theExample()
	example.Title, example.ReleaseDate = "G.I. Vorp and the Plimber", "2009-05-01"
	service, opened := newService(t, fakeTMDB{configured: true, movie: example}, nil)
	added, err := service.Add(t.Context(), movie.AddRequest{IDs: movie.IDs{TMDB: 603}, CategoryID: 5, ProfileID: 1, Monitor: movie.MonitorNone})
	if err != nil {
		t.Fatal(err)
	}
	pinProfile(t, opened, added.WorkID, 1)
	resolver := movie.Resolver{Service: service, Reader: library.NewSeriesReader(opened), DefaultProfileID: 1, Categories: categories{},
		Threshold: func() float64 { return 1.01 }}
	if id, _ := resolveAdded(t, resolver, 5, parsemovie.Info{Title: "GI Vorp Plimber", Year: 2009}, movie.IDs{}); id != added.WorkID {
		t.Errorf("the folder was placed on %d, want %d", id, added.WorkID)
	}
	if id, _ := resolveAdded(t, resolver, 5, parsemovie.Info{Title: "GI Vorp Plimber", Year: 1990}, movie.IDs{}); id == added.WorkID {
		t.Error("another year was placed on the film")
	}
}

func TestAPromoNamedAfterAFilmIsOfferedNotPlaced(t *testing.T) {
	example := theExample()
	example.Title, example.ReleaseDate = "Zorblat: Reckoning", "2026-08-01"
	service, opened := newService(t, fakeTMDB{configured: true, movie: example}, nil)
	resolver := movie.Resolver{Service: service, Reader: library.NewSeriesReader(opened), DefaultProfileID: 1, Categories: categories{}}
	for _, name := range []string{"Zorblat Reckoning A Special Look 2026 1080p WEB-DL-GRP", "Zorblat Reckoning 2026 Teaser 1080p-GRP"} {
		info, _ := parsemovie.ParsePathAt(name+".mkv", 2027)
		id, external, candidates := resolver.Resolve(t.Context(), 5, info, movie.IDs{})
		if id != 0 || external != nil || len(candidates) != 1 {
			t.Errorf("%q: work %d, external %+v, %d offered; want it offered only", name, id, external, len(candidates))
		}
	}
	info, _ := parsemovie.ParsePathAt("Zorblat Reckoning 2026 1080p-GRP.mkv", 2027)
	if id, _ := resolveAdded(t, resolver, 5, info, movie.IDs{}); id <= 0 {
		t.Errorf("the film's own name: work %d", id)
	}
	renamed, _ := parsemovie.ParsePathAt("Zorblat Reckoning (2026) Trailer 2 1080p/k3j9x0q2.mkv", 2027)
	if id, external, _ := resolver.Resolve(t.Context(), 5, renamed, movie.IDs{}); id != 0 || external != nil {
		t.Errorf("a renamed file in a trailer's folder: work %d, external %+v", id, external)
	}
	extras, _ := parsemovie.ParsePathAt("Zorblat Reckoning (2026) The Ultimate Cut + Featurettes (1080p).mkv", 2027)
	if id, _, _ := resolver.Resolve(t.Context(), 5, extras, movie.IDs{}); id <= 0 {
		t.Errorf("the film with its extras: work %d", id)
	}
}

func TestAFileNamedByTheEndOfATitleIsTheFilmOnlyAtItsLength(t *testing.T) {
	example := theExample()
	example.Title, example.ReleaseDate, example.Runtime = "Quill Solitude No Harbour", "2026-08-01", 90
	service, opened := newService(t, fakeTMDB{configured: true, movie: example}, nil)
	resolver := movie.Resolver{Service: service, Reader: library.NewSeriesReader(opened), DefaultProfileID: 1, Categories: categories{}}
	info, _ := parsemovie.ParsePathAt("No Harbour 2026 540p.mkv", 2027)
	info.DurationSec = 18 * 60
	if id, external, candidates := resolver.Resolve(t.Context(), 5, info, movie.IDs{}); id != 0 || external != nil || len(candidates) != 1 {
		t.Errorf("a short video: work %d, external %+v, %d offered; want it offered only", id, external, len(candidates))
	}
	info.DurationSec = 90 * 60
	if id, _ := resolveAdded(t, resolver, 5, info, movie.IDs{}); id <= 0 {
		t.Errorf("the film's length: work %d", id)
	}
}

func TestAFilmNamedInAnotherLanguageIsFoundByItsOtherTitles(t *testing.T) {
	example := theExample()
	example.Title, example.OriginalTitle, example.ReleaseDate = "The Quiet Harbour", "The Quiet Harbour", "2026-08-01"
	fake := fakeTMDB{configured: true, movie: example, titles: []string{"Der stille Hafen"}}
	service, opened := newService(t, fake, nil)
	resolver := movie.Resolver{Service: service, Reader: library.NewSeriesReader(opened), DefaultProfileID: 1, Categories: categories{}}
	info, _ := parsemovie.ParsePathAt("Der stille Hafen 2026 1080p-GRP.mkv", 2027)
	_, _, candidates := resolver.Resolve(t.Context(), 5, info, movie.IDs{})
	if len(candidates) != 1 || candidates[0].Fit == nil || candidates[0].Fit.Score < model.ClearLeadFloor {
		t.Errorf("candidates = %+v, want the film at a fit a lead can place", candidates)
	}
}

type listedFilm struct{ stands library.Standing }

func (l listedFilm) StandingFor(_ context.Context, _ string, _ int64, _, name string) []library.Standing {
	if library.AliasKey(name) != library.AliasKey("Examp1e") {
		return nil
	}
	return []library.Standing{l.stands}
}

// A stylised spelling a list knows places a film the library does not hold, and only the film the row's id names.
func TestAListedSpellingPlacesAFilmTheLibraryLacks(t *testing.T) {
	info := parsemovie.Info{Title: "Examp1e", Year: 1998}
	service, opened := newService(t, fakeTMDB{configured: true, movie: theExample()}, nil)
	resolver := movie.Resolver{Service: service, Reader: library.NewSeriesReader(opened), DefaultProfileID: 1, Categories: categories{},
		Lists: listedFilm{library.Standing{Name: "The Example Film", Provider: movie.ProviderTMDB, ExternalID: "9999"}}}
	if id, external, _ := resolver.Resolve(t.Context(), 5, info, movie.IDs{}); id != 0 || external != nil {
		t.Fatalf("a namesake was placed: work %d, external %+v", id, external)
	}
	resolver.Lists = listedFilm{library.Standing{Name: "The Example Film", Provider: movie.ProviderTMDB, ExternalID: "603"}}
	if id, _ := resolveAdded(t, resolver, 5, info, movie.IDs{}); id <= 0 {
		t.Errorf("work = %d, want the film placed", id)
	}
}
