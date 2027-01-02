package tmdbfeeds_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/tmdbfeeds"
	"github.com/makearr/Solarr/internal/metadata/tmdb"
	"github.com/makearr/Solarr/internal/platform/clock"
)

type charts struct {
	beside               []string
	trending, discovered []string
	query                tmdb.DiscoverQuery
	page                 int
	answer               tmdb.ListPage
	err                  error
}

func (c *charts) Discover(_ context.Context, media string, query tmdb.DiscoverQuery, page int) (tmdb.ListPage, error) {
	c.discovered, c.query, c.page = append(c.discovered, media), query, page
	return c.answer, c.err
}

func (c *charts) Trending(_ context.Context, media, window string, page int) (tmdb.ListPage, error) {
	c.trending, c.page = append(c.trending, media+"/"+window), page
	return c.answer, c.err
}

func (c *charts) Recommendations(_ context.Context, media string, id int64, page int) (tmdb.ListPage, error) {
	c.beside, c.page = append(c.beside, fmt.Sprintf("%s/%d", media, id)), page
	return c.answer, c.err
}

func (c *charts) SearchPeople(context.Context, string) ([]tmdb.PersonHit, error) {
	return []tmdb.PersonHit{{ID: 4, Name: "Some Person", KnownForDepartment: "Acting"}}, c.err
}

func (c *charts) SearchCompanies(context.Context, string) ([]tmdb.Named, error) {
	return []tmdb.Named{{ID: 5, Name: "Some Studio"}}, c.err
}

func (c *charts) WatchProviders(context.Context, string, string) ([]tmdb.Named, error) {
	return []tmdb.Named{{ID: 8, Name: "Stream One"}, {ID: 9, Name: "Other"}}, c.err
}

func (c *charts) SearchMovies(context.Context, string, int, int) ([]tmdb.MovieHit, error) {
	return []tmdb.MovieHit{{ID: 6, Title: "Some Film", ReleaseDate: "1999-01-02"}}, c.err
}

func (c *charts) Search(context.Context, string, int) ([]tmdb.Hit, error) {
	return []tmdb.Hit{{ID: 7, Name: "Some Show", FirstAirDate: "2001-03-04"}}, c.err
}

func feeds(c *charts, media string) tmdbfeeds.Feeds {
	return tmdbfeeds.Feeds{Media: media, Charts: c, Clock: clock.NewFake(time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)), Configured: func() bool { return true }}
}

func TestFeedsAreUnavailableWithoutAKeyAndSayWhy(t *testing.T) {
	f := feeds(&charts{}, tmdb.MediaMovie)
	f.Configured = func() bool { return false }
	usable, unavailable := f.RecommendationFeeds(t.Context(), 1)
	if len(usable) != 0 || len(unavailable) != 5 {
		t.Fatalf("usable %v, unavailable %v", usable, unavailable)
	}
	for _, reason := range unavailable {
		if reason != tmdbfeeds.NoKeyReason {
			t.Errorf("reason = %q", reason)
		}
	}
}

func TestEachFeedAsksTMDBForItsOwnChart(t *testing.T) {
	cases := []struct {
		feed  media.RecommendationType
		media string
		want  tmdb.DiscoverQuery
	}{
		{media.RecommendHighestRated, tmdb.MediaMovie, tmdb.DiscoverQuery{SortBy: "vote_average.desc", MinVotes: 500, WithoutGenres: []int64{35, 10764}, Language: "en"}},
		{media.RecommendHighestRated, tmdb.MediaTV, tmdb.DiscoverQuery{SortBy: "vote_average.desc", MinVotes: 200, WithoutGenres: []int64{35, 10764}, Language: "en"}},
		{media.RecommendUpcoming, tmdb.MediaMovie, tmdb.DiscoverQuery{SortBy: "popularity.desc", ReleasedFrom: "2026-11-23", WithoutGenres: []int64{35, 10764}, Language: "en"}},
		{media.RecommendClassics, tmdb.MediaMovie, tmdb.DiscoverQuery{SortBy: "vote_average.desc", MinVotes: 1000, ReleasedTo: "2001-11-23", WithoutGenres: []int64{35, 10764}, Language: "en"}},
		{media.RecommendClassics, tmdb.MediaTV, tmdb.DiscoverQuery{SortBy: "vote_average.desc", MinVotes: 300, ReleasedTo: "2001-11-23", WithoutGenres: []int64{35, 10764}, Language: "en"}},
	}
	for _, c := range cases {
		source := &charts{}
		_, _, err := feeds(source, c.media).Recommend(t.Context(), media.RecommendQuery{
			Feed: media.RecommendationFeed{Type: c.feed}, Page: 2, ClassicAgeYears: 25, Languages: []string{"en"}, ExcludeGenres: []string{"comedy", "Reality", "Unheard Of"},
		})
		if err != nil || !reflect.DeepEqual(source.query, c.want) || source.discovered[0] != c.media || source.page != 2 {
			t.Errorf("%s %s: query %+v page %d err %v, want %+v", c.media, c.feed, source.query, source.page, err, c.want)
		}
	}
	source := &charts{}
	if _, _, err := feeds(source, tmdb.MediaTV).Recommend(t.Context(), media.RecommendQuery{Feed: media.RecommendationFeed{Type: media.RecommendTrending}, Page: 1}); err != nil ||
		!reflect.DeepEqual(source.trending, []string{"tv/week"}) {
		t.Errorf("trending asked %v, %v", source.trending, err)
	}
	if _, _, err := feeds(source, tmdb.MediaTV).Recommend(t.Context(), media.RecommendQuery{Feed: media.RecommendationFeed{Type: media.RecommendCollections}, Page: 1}); err == nil {
		t.Error("collections were asked of a type")
	}
}

func TestSeveralLanguagesAreNotPushedDown(t *testing.T) {
	source := &charts{}
	_, _, _ = feeds(source, tmdb.MediaMovie).Recommend(t.Context(), media.RecommendQuery{Feed: media.RecommendationFeed{Type: media.RecommendUpcoming}, Page: 1, Languages: []string{"en", "ja"}})
	if source.query.Language != "" {
		t.Errorf("language = %q", source.query.Language)
	}
}

func TestAChartRowBecomesARecommendationWithItsDetailAndMore(t *testing.T) {
	source := &charts{answer: tmdb.ListPage{TotalPages: 3, Items: []tmdb.ListItem{{
		ID: 42, Name: "Example Show", FirstAirDate: "2019-03-02", PosterPath: "/p.jpg", Overview: "About it.", GenreIDs: []int64{18, 10765}, OriginalLanguage: "ja",
		OriginCountry: []string{"JP"}, VoteAverage: 8.4, VoteCount: 900, Popularity: 55,
	}}}}
	f := feeds(source, tmdb.MediaTV)
	f.Detail = func(_ context.Context, id int64) (tmdbfeeds.Detail, error) {
		if id != 42 {
			t.Errorf("detail of %d", id)
		}
		return tmdbfeeds.Detail{Networks: []string{"Example Network"}, Certification: "TV-14"}, nil
	}
	items, more, err := f.Recommend(t.Context(), media.RecommendQuery{Feed: media.RecommendationFeed{Type: media.RecommendTrending}, Page: 2})
	if err != nil || !more {
		t.Fatalf("more = %v, err = %v", more, err)
	}
	want := []media.Recommendation{{
		Provider: "tmdb", ExternalID: "42", Title: "Example Show", Overview: "About it.", PosterURL: "https://image.tmdb.org/t/p/original/p.jpg", Year: 2019,
		ReleasedOn: "2019-03-02", Popularity: 55, Rating: 8.4, Votes: 900, Networks: []string{"Example Network"},
		Traits: media.Traits{Genres: []string{"Drama", "Sci-Fi & Fantasy"}, OriginalLanguage: "ja", OriginCountries: []string{"JP"}, Rating: "TV-14"},
	}}
	if !reflect.DeepEqual(items, want) {
		t.Errorf("items = %+v\nwant %+v", items, want)
	}
	if _, more, _ := f.Recommend(t.Context(), media.RecommendQuery{Feed: media.RecommendationFeed{Type: media.RecommendTrending}, Page: 3}); more {
		t.Error("the last page said there is more")
	}
}

func TestAFilmIsAddedByTheMovieKeyAndAFailedChartIsAnError(t *testing.T) {
	source := &charts{answer: tmdb.ListPage{Items: []tmdb.ListItem{{ID: 7, Title: "Example Film", ReleaseDate: "1999-10-15"}}}}
	items, _, err := feeds(source, tmdb.MediaMovie).Recommend(t.Context(), media.RecommendQuery{Feed: media.RecommendationFeed{Type: media.RecommendTrending}, Page: 1})
	if err != nil || items[0].Provider != "tmdb:movie" || items[0].Year != 1999 {
		t.Errorf("item = %+v, %v", items, err)
	}
	boom := errors.New("boom")
	if _, _, err := feeds(&charts{err: boom}, tmdb.MediaMovie).Recommend(t.Context(), media.RecommendQuery{Feed: media.RecommendationFeed{Type: media.RecommendTrending}, Page: 1}); !errors.Is(err, boom) {
		t.Errorf("err = %v", err)
	}
}

func TestAnimeTrendingIsThePopularJapaneseAnimationKeyedByTheTVDBWhereKnown(t *testing.T) {
	c := &charts{answer: tmdb.ListPage{Items: []tmdb.ListItem{{ID: 7, Name: "Example Anime", FirstAirDate: "2024-04-01"}, {ID: 8, Name: "Other Anime"}}, TotalPages: 1}}
	f := feeds(c, tmdb.MediaTV)
	f.Anime, f.TVDBProvider = true, "tvdb"
	f.Detail = func(_ context.Context, id int64) (tmdbfeeds.Detail, error) {
		if id == 7 {
			return tmdbfeeds.Detail{TVDBID: 70}, nil
		}
		return tmdbfeeds.Detail{}, nil
	}
	items, _, err := f.Recommend(t.Context(), media.RecommendQuery{Feed: media.RecommendationFeed{Type: media.RecommendTrending}, Page: 1})
	if err != nil {
		t.Fatal(err)
	}
	if want := (tmdb.DiscoverQuery{SortBy: tmdb.SortPopularity, WithGenres: []int64{16}, OriginCountry: "JP"}); !reflect.DeepEqual(c.query, want) || len(c.trending) != 0 {
		t.Errorf("query %+v trending %v", c.query, c.trending)
	}
	if got := []string{items[0].Provider + ":" + items[0].ExternalID, items[1].Provider + ":" + items[1].ExternalID}; !reflect.DeepEqual(got, []string{"tvdb:70", tmdb.KeySeries + ":8"}) {
		t.Errorf("ids %v", got)
	}
}

// A page's details are read at most four at a time and the rows keep the chart's order.
func TestAPageOfDetailsIsReadWithBoundedConcurrencyAndInOrder(t *testing.T) {
	var rows []tmdb.ListItem
	for id := int64(1); id <= 12; id++ {
		rows = append(rows, tmdb.ListItem{ID: id, Name: "Show"})
	}
	f := feeds(&charts{answer: tmdb.ListPage{TotalPages: 1, Items: rows}}, tmdb.MediaTV)
	var running, peak atomic.Int64
	f.Detail = func(context.Context, int64) (tmdbfeeds.Detail, error) {
		now := running.Add(1)
		defer running.Add(-1)
		for seen := peak.Load(); now > seen && !peak.CompareAndSwap(seen, now); seen = peak.Load() {
		}
		time.Sleep(5 * time.Millisecond)
		return tmdbfeeds.Detail{Networks: []string{"Net"}}, nil
	}
	items, _, err := f.Recommend(t.Context(), media.RecommendQuery{Feed: media.RecommendationFeed{Type: media.RecommendTrending}, Page: 1})
	if err != nil || len(items) != 12 {
		t.Fatalf("items %d, %v", len(items), err)
	}
	for index, item := range items {
		if item.ExternalID != strconv.Itoa(index+1) || len(item.Networks) != 1 {
			t.Errorf("row %d = %+v, want the chart's order with its details", index, item)
		}
	}
	if peak.Load() > 4 {
		t.Errorf("%d details were read at once, want at most 4", peak.Load())
	}
}

func TestAFilmCarriesTheCreditsItsDetailNamed(t *testing.T) {
	source := &charts{answer: tmdb.ListPage{Items: []tmdb.ListItem{{ID: 7, Title: "Example Film", ReleaseDate: "1999-10-15"}}}}
	f := feeds(source, tmdb.MediaMovie)
	billed := []media.Credit{{Provider: "tmdb", ExternalID: "501", Name: "Example Actor"}}
	f.Detail = func(context.Context, int64) (tmdbfeeds.Detail, error) { return tmdbfeeds.Detail{Credits: billed}, nil }
	items, _, err := f.Recommend(t.Context(), media.RecommendQuery{Feed: media.RecommendationFeed{Type: media.RecommendTrending}, Page: 1})
	if err != nil || !reflect.DeepEqual(items[0].Credits, billed) {
		t.Errorf("credits = %+v, %v; want %+v", items[0].Credits, err, billed)
	}
}

func TestAnOwnRowBecomesADiscoverQuery(t *testing.T) {
	c := &charts{}
	query := media.RecommendQuery{Feed: media.RecommendationFeed{Type: media.RecommendFiltered}, Page: 1, Filter: media.RowFilter{
		Genre: "Horror", YearFrom: 1990, YearTo: 1999, Country: "jp", MinRating: 7.5, MinVotes: 100, MaxVotes: 900,
		Person: "4", Studio: "5", Service: "8", Region: "de", Sort: media.RowByRevenue,
	}}
	if _, _, err := feeds(c, tmdb.MediaMovie).Recommend(t.Context(), query); err != nil {
		t.Fatal(err)
	}
	want := tmdb.DiscoverQuery{SortBy: "revenue.desc", MinVotes: 100, MaxVotes: 900, MinRating: 7.5, ReleasedFrom: "1990-01-01", ReleasedTo: "1999-12-31",
		WithGenres: []int64{27}, OriginCountry: "JP", Person: 4, Company: 5, Provider: 8, WatchRegion: "de"}
	if !reflect.DeepEqual(c.query, want) {
		t.Errorf("asked %+v, want %+v", c.query, want)
	}
	query.Filter = media.RowFilter{RecentDays: 45}
	if _, _, err := feeds(c, tmdb.MediaMovie).Recommend(t.Context(), query); err != nil {
		t.Fatal(err)
	}
	if c.query.ReleasedFrom != "2026-10-09" || c.query.ReleasedTo != "2026-11-23" {
		t.Errorf("recent = %s to %s", c.query.ReleasedFrom, c.query.ReleasedTo)
	}
	query.Filter = media.RowFilter{Similar: "6"}
	if _, _, err := feeds(c, tmdb.MediaMovie).Recommend(t.Context(), query); err != nil || !reflect.DeepEqual(c.beside, []string{tmdb.MediaMovie + "/6"}) {
		t.Errorf("similar = %v, %v", c.beside, err)
	}
	query.Filter = media.RowFilter{Network: "9"}
	if _, _, err := feeds(c, tmdb.MediaTV).Recommend(t.Context(), query); err != nil || c.query.Network != 9 {
		t.Errorf("network = %+v, %v", c.query, err)
	}
	for kind, want := range map[string]string{tmdb.MediaTV: "tmdb", tmdb.MediaMovie: ""} {
		listed, _ := feeds(c, kind).RecommendationFeeds(t.Context(), 1)
		last := listed[len(listed)-1]
		if last.NetworkIDs != want || (last.Fields&media.RowNetwork != 0) != (want != "") {
			t.Errorf("%s: networks by %q, fields %b", kind, last.NetworkIDs, last.Fields)
		}
	}
	query.Filter = media.RowFilter{Genre: "No Such"}
	if _, _, err := feeds(c, tmdb.MediaMovie).Recommend(t.Context(), query); !errors.Is(err, media.ErrNotWired) {
		t.Errorf("unknown genre = %v", err)
	}
}
