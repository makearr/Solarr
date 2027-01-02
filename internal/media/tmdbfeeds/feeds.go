// Package tmdbfeeds reads TMDB's charts as the recommendation feeds of film and TV libraries.
package tmdbfeeds

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/metadata/tmdb"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/parallel"
)

// sourceKey is the provider's key in the metadata settings, which switch the feeds off with the provider.
const sourceKey = "tmdb"

// Charts is the part of the TMDB client the feeds read.
type Charts interface {
	Discover(ctx context.Context, media string, query tmdb.DiscoverQuery, page int) (tmdb.ListPage, error)
	Trending(ctx context.Context, media, window string, page int) (tmdb.ListPage, error)
	Recommendations(ctx context.Context, media string, id int64, page int) (tmdb.ListPage, error)
	SearchPeople(ctx context.Context, name string) ([]tmdb.PersonHit, error)
	SearchCompanies(ctx context.Context, name string) ([]tmdb.Named, error)
	WatchProviders(ctx context.Context, media, region string) ([]tmdb.Named, error)
	SearchMovies(ctx context.Context, term string, year, page int) ([]tmdb.MovieHit, error)
	Search(ctx context.Context, term string, year int) ([]tmdb.Hit, error)
}

// Detail is what a chart row lacks: the networks or studios and the certification.
type Detail struct {
	Networks      []string
	Certification string
	// TVDBID is the show's TheTVDB id, 0 when TMDB knows none.
	TVDBID int64
	// Credits are the people the entry bills first, for Discover's favourites.
	Credits []media.Credit
}

// The filters that make a TV chart an anime one: animation first made in Japan.
const (
	genreAnimation = 16
	originAnime    = "JP"
)

// NoKeyReason is what an unusable feed says when the owner has stored no TMDB key.
const NoKeyReason = "needs the TMDB key, under Settings, Metadata"

// Votes a feed asks of what it ranks by rating, so a handful of votes cannot top a chart.
const (
	ratedVotesFilm, classicVotesFilm = 500, 1000
	ratedVotesTV, classicVotesTV     = 200, 300
)

// Feeds recommends films (Media tmdb.MediaMovie) or shows (tmdb.MediaTV) from TMDB.
type Feeds struct {
	Media  string
	Charts Charts
	Clock  clock.Clock
	// Configured says the owner stored a TMDB key.
	Configured func() bool
	// Detail reads one entry's networks and certification; nil leaves them empty.
	Detail func(ctx context.Context, id int64) (Detail, error)
	// Anime narrows the charts to anime, with trending read as the most popular, since TMDB's trending takes no filter.
	Anime bool
	// TVDBProvider, when set, keys a show by its TheTVDB id where Detail knows it, so another source naming it by that id is the same item.
	TVDBProvider string
}

// detailWidth is how many of a page's rows have their details read at once.
const detailWidth = 4

var _ media.Recommending = Feeds{}

var feedTypes = []media.RecommendationType{media.RecommendTrending, media.RecommendHighestRated, media.RecommendUpcoming, media.RecommendClassics}

// RecommendationFeeds implements media.Recommending.
func (f Feeds) RecommendationFeeds(context.Context, int64) ([]media.RecommendationFeed, map[media.RecommendationFeed]string) {
	feeds := make([]media.RecommendationFeed, len(feedTypes))
	for index, one := range feedTypes {
		feeds[index] = media.RecommendationFeed{Type: one, Source: "TMDB", SourceKey: sourceKey, HasRating: true}
	}
	titles, networks := tmdb.KeyMovie, ""
	if f.Media == tmdb.MediaTV {
		// A network's id is stored under the source's bare name.
		titles, networks = tmdb.KeySeries, sourceKey
	}
	feeds = append(feeds, media.RecommendationFeed{Type: media.RecommendFiltered, Source: "TMDB", SourceKey: sourceKey, HasRating: true,
		Fields: f.rowFields(), PersonIDs: sourceKey, TitleIDs: titles, NetworkIDs: networks})
	if f.Configured != nil && !f.Configured() {
		unavailable := map[media.RecommendationFeed]string{}
		for _, feed := range feeds {
			unavailable[feed] = NoKeyReason
		}
		return nil, unavailable
	}
	return feeds, nil
}

// Recommend implements media.Recommending.
func (f Feeds) Recommend(ctx context.Context, query media.RecommendQuery) ([]media.Recommendation, bool, error) {
	page, err := f.read(ctx, query)
	if err != nil {
		return nil, false, fmt.Errorf("tmdb %s %s: %w", f.Media, query.Feed.Type, err)
	}
	items := make([]media.Recommendation, len(page.Items))
	for index, entry := range page.Items {
		items[index] = f.recommendation(entry)
	}
	if f.Detail != nil {
		// A page's details are read a few at a time, in the page's own order, so one slow row never makes a page wait one row at a time.
		parallel.Do(ctx, len(items), detailWidth, func(ctx context.Context, index int) error {
			detail, err := f.Detail(ctx, page.Items[index].ID)
			if err != nil {
				items[index].NetworksUnknown = true // the row is kept, marked: this call's error is not the page's
				return nil                          //nolint:nilerr // one row's failed detail must not fail the page
			}
			items[index].Networks, items[index].Traits.Rating = detail.Networks, detail.Certification
			items[index].Credits = detail.Credits
			if f.TVDBProvider != "" && detail.TVDBID > 0 {
				items[index].Provider, items[index].ExternalID = f.TVDBProvider, strconv.FormatInt(detail.TVDBID, 10)
			}
			return nil
		})
	}
	return items, query.Page < page.TotalPages, nil
}

func (f Feeds) read(ctx context.Context, query media.RecommendQuery) (tmdb.ListPage, error) {
	today := f.Clock.Now()
	day := "2006-01-02"
	votesRated, votesClassic := ratedVotesFilm, classicVotesFilm
	if f.Media == tmdb.MediaTV {
		votesRated, votesClassic = ratedVotesTV, classicVotesTV
	}
	discover := tmdb.DiscoverQuery{WithoutGenres: genreIDs(query.ExcludeGenres)}
	if len(query.Languages) == 1 {
		discover.Language = query.Languages[0]
	}
	if f.Anime {
		discover.WithGenres, discover.OriginCountry = []int64{genreAnimation}, originAnime
	}
	switch query.Feed.Type {
	case media.RecommendTrending:
		if f.Anime {
			discover.SortBy = tmdb.SortPopularity
			break
		}
		return f.Charts.Trending(ctx, f.Media, tmdb.TrendingWeek, query.Page)
	case media.RecommendHighestRated:
		discover.SortBy, discover.MinVotes = tmdb.SortRating, votesRated
	case media.RecommendUpcoming:
		discover.SortBy, discover.ReleasedFrom = tmdb.SortPopularity, today.Format(day)
	case media.RecommendFiltered:
		return f.filtered(ctx, query, discover)
	case media.RecommendClassics:
		discover.SortBy, discover.MinVotes = tmdb.SortRating, votesClassic
		discover.ReleasedTo = today.AddDate(-query.ClassicAgeYears, 0, 0).Format(day)
	default:
		return tmdb.ListPage{}, fmt.Errorf("no such feed %q", query.Feed.Type)
	}
	return f.Charts.Discover(ctx, f.Media, discover, query.Page)
}

func (f Feeds) recommendation(entry tmdb.ListItem) media.Recommendation {
	title, released, provider := entry.Title, entry.ReleaseDate, tmdb.KeyMovie
	if f.Media == tmdb.MediaTV {
		title, released, provider = entry.Name, entry.FirstAirDate, tmdb.KeySeries
	}
	year, _ := strconv.ParseInt(strings.SplitN(released, "-", 2)[0], 10, 64)
	return media.Recommendation{
		Provider: provider, ExternalID: strconv.FormatInt(entry.ID, 10), Title: title, Overview: entry.Overview, PosterURL: tmdb.ImageURL(entry.PosterPath),
		Year: year, ReleasedOn: released, Popularity: entry.Popularity, Rating: entry.VoteAverage, Votes: entry.VoteCount,
		Traits: media.Traits{Genres: tmdb.Genres(entry.GenreIDs), OriginalLanguage: entry.OriginalLanguage, OriginCountries: entry.OriginCountry},
	}
}

// genreIDs names TMDB's ids for genre names, however they are cased; a name TMDB has no id for is left to the admit rules.
func genreIDs(names []string) []int64 {
	var ids []int64
	for _, name := range names {
		for id, known := range tmdb.GenreNames {
			if strings.EqualFold(known, strings.TrimSpace(name)) {
				ids = append(ids, id)
			}
		}
	}
	slices.Sort(ids)
	return ids
}
