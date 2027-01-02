package tmdbfeeds

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/metadata/tmdb"
)

// The chart sorts only an own row asks for.
const (
	sortRevenue     = "revenue.desc"
	sortNewestFilm  = "primary_release_date.desc"
	sortNewestShows = "first_air_date.desc"
)

// TMDB keeps one genre list for films and another for shows.
var (
	filmGenres = []int64{28, 12, 16, 35, 80, 99, 18, 10751, 14, 36, 27, 10402, 9648, 10749, 878, 10770, 53, 10752, 37}
	showGenres = []int64{10759, 16, 35, 80, 99, 18, 10751, 10762, 9648, 10763, 10764, 10765, 10766, 10767, 10768, 37}
)

// rowFields are what TMDB can narrow by: anime keeps its own country and language, shows have no cast or box office.
func (f Feeds) rowFields() media.RowField {
	fields := media.RowGenre | media.RowYears | media.RowRating | media.RowVotes | media.RowRecent | media.RowStudio | media.RowSortRating | media.RowSortNewest
	if f.Media == tmdb.MediaTV {
		fields |= media.RowNetwork
	}
	if f.Anime {
		return fields
	}
	fields |= media.RowLanguage | media.RowCountry | media.RowService | media.RowSimilar
	if f.Media == tmdb.MediaMovie {
		fields |= media.RowPerson | media.RowSortRevenue
	}
	return fields
}

// filtered reads an own row from the discover chart, or from what TMDB recommends beside one title.
func (f Feeds) filtered(ctx context.Context, query media.RecommendQuery, discover tmdb.DiscoverQuery) (tmdb.ListPage, error) {
	filter := query.Filter
	ids := map[string]int64{}
	for name, text := range map[string]string{"similar": filter.Similar, "person": filter.Person, "studio": filter.Studio, "service": filter.Service, "network": filter.Network} {
		if text == "" {
			continue
		}
		id, err := strconv.ParseInt(text, 10, 64)
		if err != nil || id <= 0 {
			return tmdb.ListPage{}, fmt.Errorf("%s %q is no TMDB id: %w", name, text, media.ErrNotWired)
		}
		ids[name] = id
	}
	if filter.Similar != "" {
		return f.Charts.Recommendations(ctx, f.Media, ids["similar"], query.Page)
	}
	discover.Network, discover.Person, discover.Company, discover.Provider, discover.WatchRegion = ids["network"], ids["person"], ids["studio"], ids["service"], filter.Region
	if filter.Genre != "" {
		if discover.WithGenres = append(discover.WithGenres, genreIDs([]string{filter.Genre})...); len(genreIDs([]string{filter.Genre})) == 0 {
			return tmdb.ListPage{}, fmt.Errorf("TMDB has no genre %q: %w", filter.Genre, media.ErrNotWired)
		}
	}
	if filter.Language != "" {
		discover.Language = filter.Language
	}
	if filter.Country != "" {
		discover.OriginCountry = strings.ToUpper(filter.Country)
	}
	discover.MinRating, discover.MinVotes, discover.MaxVotes = filter.MinRating, int(filter.MinVotes), int(filter.MaxVotes)
	if filter.YearFrom > 0 {
		discover.ReleasedFrom = fmt.Sprintf("%04d-01-01", filter.YearFrom)
	}
	if filter.YearTo > 0 {
		discover.ReleasedTo = fmt.Sprintf("%04d-12-31", filter.YearTo)
	}
	if filter.RecentDays > 0 {
		today := f.Clock.Now()
		discover.ReleasedFrom, discover.ReleasedTo = today.AddDate(0, 0, -filter.RecentDays).Format("2006-01-02"), today.Format("2006-01-02")
	}
	switch filter.Sort {
	case media.RowByRating:
		// A handful of votes must not top a chart ranked by rating.
		discover.SortBy = tmdb.SortRating
		if discover.MinVotes == 0 {
			discover.MinVotes = ratedVotesTV
		}
	case media.RowByNewest:
		discover.SortBy = sortNewestFilm
		if f.Media == tmdb.MediaTV {
			discover.SortBy = sortNewestShows
		}
		if discover.ReleasedTo == "" {
			discover.ReleasedTo = f.Clock.Now().Format("2006-01-02")
		}
	case media.RowByRevenue:
		discover.SortBy = sortRevenue
	default:
		discover.SortBy = tmdb.SortPopularity
	}
	return f.Charts.Discover(ctx, f.Media, discover, query.Page)
}

var _ media.RowOptioning = Feeds{}

// RowOptions implements media.RowOptioning.
func (f Feeds) RowOptions(ctx context.Context, _ int64, field media.RowField, query, region string) ([]media.RowOption, error) {
	if f.Configured != nil && !f.Configured() || f.rowFields()&field == 0 {
		return nil, nil
	}
	query = strings.TrimSpace(query)
	var out []media.RowOption
	switch {
	case field == media.RowGenre:
		ids := filmGenres
		if f.Media == tmdb.MediaTV {
			ids = showGenres
		}
		for _, id := range ids {
			out = append(out, media.RowOption{ID: tmdb.GenreNames[id], Name: tmdb.GenreNames[id]})
		}
	case field == media.RowService && region != "":
		services, err := f.Charts.WatchProviders(ctx, f.Media, strings.ToUpper(region))
		if err != nil {
			return nil, err
		}
		for _, one := range services {
			if strings.Contains(strings.ToLower(one.Name), strings.ToLower(query)) {
				out = append(out, media.RowOption{ID: strconv.FormatInt(one.ID, 10), Name: one.Name})
			}
		}
	case query == "":
		return nil, nil
	case field == media.RowStudio:
		companies, err := f.Charts.SearchCompanies(ctx, query)
		if err != nil {
			return nil, err
		}
		for _, one := range companies {
			out = append(out, media.RowOption{ID: strconv.FormatInt(one.ID, 10), Name: one.Name})
		}
	case field == media.RowPerson:
		people, err := f.Charts.SearchPeople(ctx, query)
		if err != nil {
			return nil, err
		}
		for _, one := range people {
			out = append(out, media.RowOption{ID: strconv.FormatInt(one.ID, 10), Name: one.Name, Detail: one.KnownForDepartment})
		}
	case field == media.RowSimilar && f.Media == tmdb.MediaMovie:
		films, err := f.Charts.SearchMovies(ctx, query, 0, 1)
		if err != nil {
			return nil, err
		}
		for _, one := range films {
			out = append(out, media.RowOption{ID: strconv.FormatInt(one.ID, 10), Name: one.Title, Detail: year(one.ReleaseDate)})
		}
	case field == media.RowSimilar:
		shows, err := f.Charts.Search(ctx, query, 0)
		if err != nil {
			return nil, err
		}
		for _, one := range shows {
			out = append(out, media.RowOption{ID: strconv.FormatInt(one.ID, 10), Name: one.Name, Detail: year(one.FirstAirDate)})
		}
	}
	return out, nil
}

func year(date string) string {
	released, _, _ := strings.Cut(date, "-")
	return released
}
