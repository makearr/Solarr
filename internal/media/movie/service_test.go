package movie_test

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/storetest"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/movie"
	"github.com/makearr/Solarr/internal/metadata/imdbdata"
	"github.com/makearr/Solarr/internal/metadata/radarrmeta"
	"github.com/makearr/Solarr/internal/metadata/tmdb"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/migrations"
)

var addNow = time.Date(2026, 10, 2, 12, 0, 0, 0, time.UTC)

func newLibrary(t *testing.T) *store.Store {
	t.Helper()
	directory := t.TempDir()
	backups := filepath.Join(directory, "backups")
	if err := os.MkdirAll(backups, 0o755); err != nil {
		t.Fatal(err)
	}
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

type fakeTMDB struct {
	configured bool
	movie      tmdb.Movie
	err        error
	titles     []string
}

func (f fakeTMDB) Configured() bool { return f.configured }
func (f fakeTMDB) Movie(context.Context, int64) (tmdb.Movie, error) {
	return f.movie, f.err
}
func (f fakeTMDB) SearchMovies(context.Context, string, int, int) ([]tmdb.MovieHit, error) {
	return []tmdb.MovieHit{{ID: f.movie.ID, Title: f.movie.Title, ReleaseDate: f.movie.ReleaseDate}}, f.err
}
func (f fakeTMDB) FindMovieByIMDb(context.Context, string) (tmdb.MovieHit, error) {
	return tmdb.MovieHit{ID: f.movie.ID}, f.err
}
func (f fakeTMDB) MovieTitles(context.Context, int64) ([]string, error) {
	return f.titles, nil
}
func (fakeTMDB) CollectionNames(context.Context, int64) ([]tmdb.LocalName, error) {
	return nil, nil
}

func (f fakeTMDB) Collection(context.Context, int64) (tmdb.CollectionDetail, error) {
	return tmdb.CollectionDetail{}, nil
}

type fakeProxy struct {
	movie radarrmeta.Movie
	err   error
}

func (f fakeProxy) Movie(context.Context, int64) (radarrmeta.Movie, error)   { return f.movie, f.err }
func (f fakeProxy) ByIMDb(context.Context, string) (radarrmeta.Movie, error) { return f.movie, f.err }
func (f fakeProxy) Search(context.Context, string, int) ([]radarrmeta.Movie, error) {
	return []radarrmeta.Movie{f.movie}, f.err
}

func theExample() tmdb.Movie {
	movie := tmdb.Movie{ID: 603, IMDbID: "tt0000001", Title: "The Example Film", OriginalTitle: "The Example Film", Overview: "A hacker.", ReleaseDate: "1999-03-30",
		Runtime: 136, OriginalLanguage: "en", VoteAverage: 8.2, VoteCount: 100, PosterPath: "/p.jpg", Genres: []tmdb.Genre{{ID: 1, Name: "Action"}}}
	movie.Collection = &tmdb.Collection{ID: 2344, Name: "The Example Collection"}
	movie.Credits.Cast = []tmdb.MovieCast{{ID: 6384, Name: "Jane Actor", Character: "Neo", Order: 0}}
	movie.Credits.Crew = []tmdb.MovieCrew{{ID: 9340, Name: "Sam Director", Job: "Director"}}
	movie.ReleaseDates.Results = []struct {
		Country string             `json:"iso_3166_1"`
		Dates   []tmdb.ReleaseDate `json:"release_dates"`
	}{{Country: "US", Dates: []tmdb.ReleaseDate{
		{Type: tmdb.ReleaseTheatrical, Date: "1999-03-31T00:00:00Z", Certification: "R"},
		{Type: tmdb.ReleasePhysical, Date: "1999-09-21T00:00:00Z"},
	}}}
	return movie
}

func newService(t *testing.T, source movie.TMDBSource, proxy movie.ProxySource) (movie.Service, *store.Store) {
	t.Helper()
	opened := newLibrary(t)
	fake := clock.NewFakeAtEpoch()
	fake.Set(addNow)
	return movie.Service{
		TMDB: source, Proxy: proxy, Series: library.NewSeries(opened), Reader: library.NewSeriesReader(opened),
		Desired: library.NewDesired(opened), Franchises: library.NewFranchises(opened), Exclusions: library.NewExclusions(opened), Clock: fake,
	}, opened
}

// A film no source knows is refused, unless the caller knows it: Radarr's own title, year and ids (48 live films of a
// real Radarr, shorts and TV specials, were refused on import 2026-10-21).
func TestAddStoresTheFallbackWhenNoSourceKnowsTheMovie(t *testing.T) {
	service, opened := newService(t, fakeTMDB{configured: true, err: tmdb.ErrNotFound}, nil)
	request := movie.AddRequest{IDs: movie.IDs{TMDB: 779451}, CategoryID: 5, ProfileID: 1, Monitor: movie.MonitorMovieOnly}
	if _, err := service.Add(t.Context(), request); !errors.Is(err, movie.ErrNoSource) {
		t.Fatalf("without a fallback: err = %v, want ErrNoSource", err)
	}
	request.Fallback = &movie.Movie{IDs: movie.IDs{TMDB: 779451, IMDb: "tt7524614"}, Title: "A Short Return", Year: 2017}
	added, err := service.Add(t.Context(), request)
	if err != nil || !added.Created {
		t.Fatalf("with a fallback: %+v, %v", added, err)
	}
	series := library.NewSeries(opened)
	for provider, id := range map[string]string{movie.ProviderTMDB: "779451", movie.ProviderIMDb: "tt7524614"} {
		if work, found, err := series.WorkByProviderID(t.Context(), movie.MediaType, provider, id); err != nil || !found || work != added.WorkID {
			t.Errorf("work by %s = %d %v %v", provider, work, found, err)
		}
	}
	// Another app's record alone is shown as unconfirmed.
	var state string
	if err := opened.Read().QueryRowContext(t.Context(), "SELECT value FROM work_classification WHERE work_id = ? AND kind = ?", added.WorkID, library.MetadataStateKind).Scan(&state); err != nil || state != "provisional" {
		t.Errorf("metadata state = %q, %v; want provisional", state, err)
	}
	// A source that answers without a title is no answer either.
	untitled, _ := newService(t, fakeTMDB{configured: true, movie: tmdb.Movie{ID: 779452, ReleaseDate: "2010-06-01"}}, nil)
	request.IDs.TMDB, request.Fallback.IDs.TMDB = 779452, 779452
	if named, err := untitled.Add(t.Context(), request); err != nil || named.Movie.Title != "A Short Return" {
		t.Errorf("an untitled answer: %q, %v; want the fallback's title", named.Movie.Title, err)
	}
	var title string
	var year sql.NullInt64
	if err := opened.Read().QueryRowContext(t.Context(), "SELECT canonical_title, year FROM work WHERE id = ?", added.WorkID).Scan(&title, &year); err != nil ||
		title != "A Short Return" || year.Int64 != 2017 {
		t.Errorf("work = %q %v, %v", title, year, err)
	}
}

func TestAddStoresTheMovieItsOneWantedItemItsReleaseDayAndFranchise(t *testing.T) {
	service, opened := newService(t, fakeTMDB{configured: true, movie: theExample()}, nil)
	added, err := service.Add(t.Context(), movie.AddRequest{IDs: movie.IDs{TMDB: 603}, CategoryID: 5, ProfileID: 1, Monitor: movie.MonitorMovieOnly})
	if err != nil {
		t.Fatal(err)
	}
	pinProfile(t, opened, added.WorkID, 1)
	if !added.Created || added.WorkID == 0 || added.ItemID == 0 {
		t.Fatalf("add = %+v", added)
	}
	item, err := library.NewDesired(opened).Get(t.Context(), added.ItemID)
	if err != nil || item.SatisfactionKind != "SET" || item.Monitored != 1 || !item.RequiredCount.Valid || item.RequiredCount.Int64 != 1 {
		t.Errorf("item = %+v, %v; want a monitored SET item needing one file", item, err)
	}
	if work, found, err := library.NewSeries(opened).WorkByProviderID(t.Context(), movie.MediaType, movie.ProviderIMDb, "tt0000001"); err != nil || !found || work != added.WorkID {
		t.Errorf("work by imdb id = %d %v %v", work, found, err)
	}
	if id, found, err := library.NewSeries(opened).WorkByProviderID(t.Context(), movie.MediaType, movie.ProviderTMDB, "603"); err != nil || !found || id != added.WorkID {
		t.Errorf("work by tmdb id = %d %v %v", id, found, err)
	}
	facts, err := library.NewSeriesReader(opened).NamingFacts(t.Context(), added.WorkID, movie.ProviderCollection)
	if want := (library.NamingFacts{Certification: "R", Franchise: "The Example Collection"}); err != nil || facts != want {
		t.Errorf("naming facts = %+v, %v; want %+v", facts, err, want)
	}
	if other, err := library.NewSeriesReader(opened).NamingFacts(t.Context(), added.WorkID, movie.ProviderWikidata); err != nil || other.Franchise != "" {
		t.Errorf("another source's franchise = %+v, %v", other, err)
	}
	collections, err := library.NewFranchises(opened).Join(t.Context(), movie.MediaType, movie.ProviderCollection, "2344", "The Example Collection", added.WorkID)
	if err != nil || collections == 0 {
		t.Errorf("the add already joined the franchise; joining again = %d, %v", collections, err)
	}
	if again, err := service.Add(t.Context(), movie.AddRequest{IDs: movie.IDs{TMDB: 603}, CategoryID: 5, ProfileID: 1}); err != nil || again.WorkID != added.WorkID || again.Created {
		t.Errorf("adding a held movie = %+v, %v; want the same work, not created", again, err)
	}
}

func TestAddWithNoMonitoringLeavesTheItemUnmonitored(t *testing.T) {
	service, opened := newService(t, fakeTMDB{configured: true, movie: theExample()}, nil)
	added, err := service.Add(t.Context(), movie.AddRequest{IDs: movie.IDs{TMDB: 603}, CategoryID: 5, ProfileID: 1, Monitor: movie.MonitorNone})
	if err != nil {
		t.Fatal(err)
	}
	pinProfile(t, opened, added.WorkID, 1)
	if item, _ := library.NewDesired(opened).Get(t.Context(), added.ItemID); item.Monitored != 0 {
		t.Errorf("monitored = %d, want 0", item.Monitored)
	}
}

func TestFetchFallsBackToRadarrsServiceWhenTMDBHasNoKey(t *testing.T) {
	proxy := fakeProxy{movie: radarrmeta.Movie{TMDBID: 603, IMDbID: "tt0000001", Title: "The Example Film", Year: 1999, InCinemas: "1999-03-31T00:00:00Z", PhysicalRelease: "1999-11-25T00:00:00Z"}}
	service, _ := newService(t, fakeTMDB{configured: false}, proxy)
	fetched, err := service.Fetch(t.Context(), movie.IDs{TMDB: 603})
	if err != nil || fetched.Title != "The Example Film" || fetched.Physical != "1999-11-25" || len(fetched.Sources) != 1 || fetched.Sources[0] != "radarr" {
		t.Errorf("fetched = %+v, %v", fetched, err)
	}
	none, _ := newService(t, fakeTMDB{configured: false}, nil)
	if _, err := none.Fetch(t.Context(), movie.IDs{TMDB: 603}); err == nil {
		t.Error("with no source at all a fetch must fail")
	}
}

func TestFetchMergesTMDBAndTheProxyWithTMDBFirst(t *testing.T) {
	proxy := fakeProxy{movie: radarrmeta.Movie{TMDBID: 603, Title: "Example (other)", DigitalRelease: "2001-03-19T00:00:00Z",
		MovieRatings: map[string]radarrmeta.Rating{"Imdb": {Count: 10, Value: 8.7}}}}
	service, _ := newService(t, fakeTMDB{configured: true, movie: theExample()}, proxy)
	fetched, err := service.Fetch(t.Context(), movie.IDs{TMDB: 603})
	if err != nil {
		t.Fatal(err)
	}
	if fetched.Title != "The Example Film" || fetched.Digital != "2001-03-19" || len(fetched.Ratings) != 2 {
		t.Errorf("merged = %+v: TMDB's title wins, the proxy fills the digital date and adds IMDb's rating", fetched)
	}
}

func TestSearchPrefersTMDBAndFallsBackToTheProxy(t *testing.T) {
	service, _ := newService(t, fakeTMDB{configured: true, movie: theExample()}, fakeProxy{})
	if got, err := service.Search(t.Context(), "example", 1999, 10); err != nil || len(got) != 1 || got[0].TMDBID != 603 || got[0].Year != 1999 {
		t.Errorf("tmdb search = %+v, %v", got, err)
	}
	proxyOnly, _ := newService(t, fakeTMDB{configured: false}, fakeProxy{movie: radarrmeta.Movie{TMDBID: 1, Title: "Only Here", Year: 2020}})
	if got, err := proxyOnly.Search(t.Context(), "only", 0, 10); err != nil || len(got) != 1 || got[0].Title != "Only Here" {
		t.Errorf("proxy search = %+v, %v", got, err)
	}
}

func TestALibrarysOrderDecidesWhoSuppliesAndWhoOnlyFills(t *testing.T) {
	proxy := fakeProxy{movie: radarrmeta.Movie{TMDBID: 603, Title: "Example (other)", DigitalRelease: "2001-03-19T00:00:00Z"}}
	service, _ := newService(t, fakeTMDB{configured: true, movie: theExample()}, proxy)
	orders := map[int64][]string{1: {"radarr", "tmdb"}, 2: {"tmdb"}, 3: {"radarr"}}
	service.PriorityFor = func(categoryID int64) []string { return orders[categoryID] }

	first, _ := service.FetchFor(t.Context(), 1, movie.IDs{TMDB: 603})
	if first.Title != "Example (other)" || first.RuntimeMin == 0 {
		t.Errorf("radarr first: %q runtime %d min; want its title, with what it lacks filled from TMDB", first.Title, first.RuntimeMin)
	}
	onlyTMDB, _ := service.FetchFor(t.Context(), 2, movie.IDs{TMDB: 603})
	if onlyTMDB.Title != "The Example Film" || onlyTMDB.Digital != "" {
		t.Errorf("a provider left out is not asked: %+v", onlyTMDB)
	}
	onlyRadarr, _ := service.FetchFor(t.Context(), 3, movie.IDs{TMDB: 603})
	if onlyRadarr.Title != "Example (other)" || len(onlyRadarr.Sources) != 1 {
		t.Errorf("only radarr: %+v", onlyRadarr)
	}
}

// pagedTMDB answers `total` hits in TMDB's pages of 20, recording which pages were asked for.
type pagedTMDB struct {
	fakeTMDB
	total int
	pages *[]int
}

func (f pagedTMDB) SearchMovies(_ context.Context, _ string, _, page int) ([]tmdb.MovieHit, error) {
	*f.pages = append(*f.pages, page)
	var hits []tmdb.MovieHit
	for index := (page - 1) * tmdb.SearchPageSize; index < min(page*tmdb.SearchPageSize, f.total); index++ {
		hits = append(hits, tmdb.MovieHit{ID: int64(index + 1)})
	}
	return hits, nil
}

// The Add page's More asks for a larger limit: TMDB's pages are read until it is met or a page runs short.
func TestSearchReadsAsManyTMDBPagesAsTheLimitNeeds(t *testing.T) {
	for _, test := range []struct {
		total, limit int
		wantPages    []int
		wantHits     int
	}{
		{total: 45, limit: 20, wantPages: []int{1}, wantHits: 20},
		{total: 45, limit: 40, wantPages: []int{1, 2}, wantHits: 40},
		{total: 45, limit: 100, wantPages: []int{1, 2, 3}, wantHits: 45},
		{total: 5, limit: 60, wantPages: []int{1}, wantHits: 5},
	} {
		var pages []int
		service := movie.Service{TMDB: pagedTMDB{fakeTMDB: fakeTMDB{configured: true}, total: test.total, pages: &pages}}
		found, err := service.Search(t.Context(), "example", 0, test.limit)
		if err != nil {
			t.Fatalf("Search(limit %d): %v", test.limit, err)
		}
		if len(found) != test.wantHits || !slices.Equal(pages, test.wantPages) {
			t.Errorf("Search(total %d, limit %d) = %d hits from pages %v, want %d from %v",
				test.total, test.limit, len(found), pages, test.wantHits, test.wantPages)
		}
	}
}

// yearStrictTMDB finds the film only when searched without a year, as TMDB does for a title ending in a number.
type yearStrictTMDB struct{ fakeTMDB }

func (f yearStrictTMDB) SearchMovies(ctx context.Context, term string, year, page int) ([]tmdb.MovieHit, error) {
	if year != 0 {
		return nil, nil
	}
	return f.fakeTMDB.SearchMovies(ctx, term, year, page)
}

// emptyTMDB finds nothing under any name.
type emptyTMDB struct{ fakeTMDB }

func (emptyTMDB) SearchMovies(context.Context, string, int, int) ([]tmdb.MovieHit, error) {
	return nil, nil
}

func TestANameTMDBDoesNotFindIsAskedAtRadarrsService(t *testing.T) {
	source := emptyTMDB{fakeTMDB{configured: true}}
	service, _ := newService(t, source, fakeProxy{movie: radarrmeta.Movie{IMDbID: "tt0000009", Title: "Only Here", Year: 2020}})
	found, err := movie.Catalog{Service: service}.LookupWorks(t.Context(), media.AddLookup{Kind: "movie", Query: "Only Here", Limit: 10})
	if err != nil || len(found) != 1 || found[0].Provider != movie.ProviderIMDb || found[0].ExternalID != "tt0000009" {
		t.Errorf("lookup = %+v, %v; want the service's film by its IMDb id", found, err)
	}
	if got, err := service.Search(t.Context(), "only here", 2020, 10); err != nil || len(got) != 0 {
		t.Errorf("with a year = %+v, %v; want the caller to widen it", got, err)
	}
	down, _ := newService(t, source, fakeProxy{err: errors.New("down")})
	if got, err := down.Search(t.Context(), "only here", 0, 10); err != nil || len(got) != 0 {
		t.Errorf("TMDB's empty answer stands when the service fails: %+v, %v", got, err)
	}
}

func TestLookupKeepsANumberEndingTheNameWhenAsAYearItFindsNothing(t *testing.T) {
	service, _ := newService(t, yearStrictTMDB{fakeTMDB{configured: true, movie: theExample()}}, fakeProxy{})
	catalog := movie.Catalog{Service: service}
	found, err := catalog.LookupWorks(t.Context(), media.AddLookup{Kind: "movie", Query: "Example 2049", Limit: 10})
	if err != nil || len(found) != 1 || found[0].ExternalID != "603" {
		t.Errorf("lookup = %+v, %v; want the film found without the year", found, err)
	}
}

// meeting answers once every source of a fetch is waiting inside its call at the same time.
type meeting struct {
	arrived sync.WaitGroup
}

func (m *meeting) wait() {
	m.arrived.Done()
	m.arrived.Wait()
}

type meetingTMDB struct {
	fakeTMDB
	meet *meeting
}

func (f meetingTMDB) Movie(ctx context.Context, id int64) (tmdb.Movie, error) {
	f.meet.wait()
	return f.fakeTMDB.Movie(ctx, id)
}

type meetingProxy struct {
	fakeProxy
	meet *meeting
}

func (f meetingProxy) Movie(ctx context.Context, id int64) (radarrmeta.Movie, error) {
	f.meet.wait()
	return f.fakeProxy.Movie(ctx, id)
}

func TestFetchAsksEverySourceAtOnce(t *testing.T) {
	meet := &meeting{}
	meet.arrived.Add(2)
	proxy := meetingProxy{fakeProxy: fakeProxy{movie: radarrmeta.Movie{TMDBID: 603, Title: "Example (other)"}}, meet: meet}
	service, _ := newService(t, meetingTMDB{fakeTMDB: fakeTMDB{configured: true, movie: theExample()}, meet: meet}, proxy)

	done := make(chan movie.Movie, 1)
	go func() {
		fetched, _ := service.FetchFor(t.Context(), 1, movie.IDs{TMDB: 603})
		done <- fetched
	}()
	select {
	case fetched := <-done:
		if fetched.Title != "The Example Film" || len(fetched.Sources) != 2 {
			t.Errorf("merged result: %+v", fetched)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the sources were asked one after another: neither call left while the other waited")
	}
}

type fakeDataset struct{ err error }

func (f fakeDataset) Rating(context.Context, string) (float64, int64, error) {
	return 7.4, 3100, f.err
}

func TestFetchTakesIMDbsRatingFromTheDatasetAheadOfTheProxysNumber(t *testing.T) {
	proxy := fakeProxy{movie: radarrmeta.Movie{TMDBID: 603, MovieRatings: map[string]radarrmeta.Rating{"Imdb": {Count: 10, Value: 8.7}}}}
	service, _ := newService(t, fakeTMDB{configured: true, movie: theExample()}, proxy)
	service.IMDb = fakeDataset{}
	service.PriorityFor = func(int64) []string { return []string{"tmdb", "imdb", "radarr"} }
	fetched, err := service.FetchFor(t.Context(), 1, movie.IDs{TMDB: 603, IMDb: "tt0000001"})
	if err != nil {
		t.Fatal(err)
	}
	var imdb []movie.Rating
	for _, rating := range fetched.Ratings {
		if rating.Provider == "imdb" {
			imdb = append(imdb, rating)
		}
	}
	if want := []movie.Rating{{Provider: "imdb", Score: 7.4, Votes: 3100}}; !reflect.DeepEqual(imdb, want) {
		t.Errorf("imdb ratings = %+v, want %+v", imdb, want)
	}
}

func TestFetchLeavesOutTheDatasetRatingForATitleItDoesNotHold(t *testing.T) {
	service, _ := newService(t, fakeTMDB{configured: true, movie: theExample()}, nil)
	service.IMDb = fakeDataset{err: imdbdata.ErrNotFound}
	service.PriorityFor = func(int64) []string { return []string{"tmdb", "imdb"} }
	fetched, err := service.FetchFor(t.Context(), 1, movie.IDs{TMDB: 603, IMDb: "tt0000001"})
	if err != nil {
		t.Fatal(err)
	}
	for _, rating := range fetched.Ratings {
		if rating.Provider == "imdb" {
			t.Errorf("a rating the dataset does not hold appeared: %+v", rating)
		}
	}
}

// A refresh during a TMDB outage would store the proxy's shorter credit list over the full one.
func TestRefreshIsSkippedWhileTMDBIsDown(t *testing.T) {
	service, _ := newService(t, fakeTMDB{configured: true, movie: theExample()}, fakeProxy{movie: radarrmeta.Movie{TMDBID: 603, Title: "The Example Film"}})
	added, err := service.Add(t.Context(), movie.AddRequest{IDs: movie.IDs{TMDB: 603}, CategoryID: 5, ProfileID: 1, Monitor: movie.MonitorMovieOnly})
	if err != nil {
		t.Fatal(err)
	}
	service.TMDB = fakeTMDB{configured: true, err: errors.New("timeout")}
	if _, err := service.Refresh(t.Context(), movie.RefreshRequest{WorkID: added.WorkID, CategoryID: 5, Force: true}); !errors.Is(err, media.ErrSourceUnavailable) {
		t.Fatalf("refresh while TMDB is down: err = %v, want ErrSourceUnavailable", err)
	}
	service.TMDB = fakeTMDB{configured: true, err: tmdb.ErrNotFound}
	if _, err := service.Refresh(t.Context(), movie.RefreshRequest{WorkID: added.WorkID, CategoryID: 5, Force: true}); errors.Is(err, media.ErrSourceUnavailable) {
		t.Fatalf("refresh with TMDB answering not-found: err = %v, want it to go ahead", err)
	}
}

// tmdbRemovingTheWork removes the film while the providers are being asked, as a revert does under a running refresh.
type tmdbRemovingTheWork struct {
	fakeTMDB
	remove func()
}

func (f tmdbRemovingTheWork) Movie(ctx context.Context, id int64) (tmdb.Movie, error) {
	f.remove()
	return f.fakeTMDB.Movie(ctx, id)
}

func TestRefreshOfAFilmRemovedMeanwhileStoresNothing(t *testing.T) {
	service, opened := newService(t, fakeTMDB{configured: true, movie: theExample()}, fakeProxy{movie: radarrmeta.Movie{TMDBID: 603, Title: "The Example Film"}})
	added, err := service.Add(t.Context(), movie.AddRequest{IDs: movie.IDs{TMDB: 603}, CategoryID: 5, ProfileID: 1, Monitor: movie.MonitorMovieOnly})
	if err != nil {
		t.Fatal(err)
	}
	service.TMDB = tmdbRemovingTheWork{fakeTMDB: fakeTMDB{configured: true, movie: theExample()}, remove: func() {
		if _, err := opened.WriteDB().ExecContext(t.Context(), `DELETE FROM work WHERE id = ?`, added.WorkID); err != nil {
			t.Error(err)
		}
	}}
	if _, err := service.Refresh(t.Context(), movie.RefreshRequest{WorkID: added.WorkID, CategoryID: 5, Force: true}); err != nil {
		t.Fatalf("refresh of a removed film: %v, want it to end quietly", err)
	}
	var works int
	if err := opened.WriteDB().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM work`).Scan(&works); err != nil || works != 0 {
		t.Errorf("works after the refresh = %d (%v), want 0", works, err)
	}
}

// A film's actor whose name differs from a music artist's only in punctuation is asked about by the Wikidata bridge, as
// a series' actor is.
func TestAFilmCreditReachesTheBridge(t *testing.T) {
	service, opened := newService(t, fakeTMDB{configured: true, movie: theExample()}, nil)
	people := library.NewPeople(opened)
	if _, err := people.ResolvePerson(t.Context(), addNow, library.PersonLink{Provider: "musicbrainz:artist", ExternalID: "m1", Person: library.PersonIdentity{Name: "Jane-Actor"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Add(t.Context(), movie.AddRequest{IDs: movie.IDs{TMDB: 603}, CategoryID: 5, ProfileID: 1, Monitor: movie.MonitorMovieOnly}); err != nil {
		t.Fatal(err)
	}
	candidates, err := people.BridgeCandidates(t.Context(), 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(candidates) != 1 || candidates[0].TMDBID != "6384" {
		t.Errorf("candidates = %+v, want the actor 6384 alone", candidates)
	}
}
