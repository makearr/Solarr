package tmdb

import (
	"context"
	"net/url"
	"strconv"
	"strings"
)

// The two kinds of entry a TMDB list or chart holds, as TMDB names them.
const (
	MediaTV    = "tv"
	MediaMovie = "movie"
)

// The windows TMDB's trending chart is counted over.
const (
	TrendingDay  = "day"
	TrendingWeek = "week"
)

// ListItem is one entry of a TMDB list or chart: a show (Name, FirstAirDate) or a film (Title, ReleaseDate).
type ListItem struct {
	ID           int64  `json:"id"`
	MediaType    string `json:"media_type"`
	Name         string `json:"name"`
	Title        string `json:"title"`
	FirstAirDate string `json:"first_air_date"`
	ReleaseDate  string `json:"release_date"`
	PosterPath   string `json:"poster_path"`
	// What a chart row also carries; a list row leaves them empty.
	Overview         string   `json:"overview"`
	GenreIDs         []int64  `json:"genre_ids"`
	OriginalLanguage string   `json:"original_language"`
	OriginCountry    []string `json:"origin_country"`
	VoteAverage      float64  `json:"vote_average"`
	VoteCount        int64    `json:"vote_count"`
	Popularity       float64  `json:"popularity"`
}

// ListPage is one page of a list or chart, and how many pages it has.
type ListPage struct {
	Items      []ListItem
	TotalPages int
}

// List reads one page of a public list by its id.
func (c Client) List(ctx context.Context, listID string, page int) (ListPage, error) {
	var answer struct {
		Items      []ListItem `json:"items"`
		TotalPages int        `json:"total_pages"`
	}
	err := c.get(ctx, "/list/"+url.PathEscape(listID), url.Values{"page": {strconv.Itoa(page)}}, &answer)
	return ListPage{Items: answer.Items, TotalPages: answer.TotalPages}, err
}

// Trending reads one page of what is trending of a kind (MediaTV, MediaMovie) over a window.
func (c Client) Trending(ctx context.Context, media, window string, page int) (ListPage, error) {
	return c.chart(ctx, "/trending/"+url.PathEscape(media)+"/"+url.PathEscape(window), media, page)
}

// Popular reads one page of the most popular of a kind (MediaTV, MediaMovie).
func (c Client) Popular(ctx context.Context, media string, page int) (ListPage, error) {
	return c.chart(ctx, "/"+url.PathEscape(media)+"/popular", media, page)
}

// chart reads a chart page, whose entries are all of one kind and may not say so.
func (c Client) chart(ctx context.Context, path, media string, page int) (ListPage, error) {
	return c.chartWith(ctx, path, media, url.Values{"page": {strconv.Itoa(page)}})
}

func (c Client) chartWith(ctx context.Context, path, media string, values url.Values) (ListPage, error) {
	var answer struct {
		Results    []ListItem `json:"results"`
		TotalPages int        `json:"total_pages"`
	}
	if err := c.get(ctx, path, values, &answer); err != nil {
		return ListPage{}, err
	}
	for i := range answer.Results {
		answer.Results[i].MediaType = media
	}
	return ListPage{Items: answer.Results, TotalPages: answer.TotalPages}, nil
}

// The orders a discover query sorts by.
const (
	SortPopularity = "popularity.desc"
	SortRating     = "vote_average.desc"
)

// DiscoverQuery narrows TMDB's discover chart; what TMDB cannot push down the caller checks itself.
type DiscoverQuery struct {
	SortBy   string
	MinVotes int
	// ReleasedFrom and ReleasedTo are ISO dates on the first release (a film's primary release, a show's first air date); empty is open.
	ReleasedFrom, ReleasedTo  string
	WithGenres, WithoutGenres []int64
	// Language is one original language; empty is any.
	Language string
	// OriginCountry is one country of origin (ISO 3166-1); empty is any.
	OriginCountry string
	// MinRating and MaxVotes narrow by the vote average and count; 0 is open.
	MinRating float64
	MaxVotes  int
	// Network narrows shows to one TV network.
	Network int64
	// Person, Company and Provider are TMDB ids, 0 for any; a provider is a streaming service of WatchRegion.
	Person, Company, Provider int64
	WatchRegion               string
}

// Recommendations reads one page of what TMDB suggests to someone who liked one film or show.
func (c Client) Recommendations(ctx context.Context, media string, id int64, page int) (ListPage, error) {
	return c.chart(ctx, "/"+url.PathEscape(media)+"/"+strconv.FormatInt(id, 10)+"/recommendations", media, page)
}

// Named is a company or a streaming service by TMDB id.
type Named struct {
	ID   int64
	Name string
}

// SearchCompanies finds studios and production companies by name.
func (c Client) SearchCompanies(ctx context.Context, name string) ([]Named, error) {
	var answer struct {
		Results []struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
		} `json:"results"`
	}
	err := c.get(ctx, "/search/company", url.Values{"query": {name}}, &answer)
	out := make([]Named, len(answer.Results))
	for index, one := range answer.Results {
		out[index] = Named{ID: one.ID, Name: one.Name}
	}
	return out, err
}

// WatchProviders are the streaming services TMDB knows in a region (ISO 3166-1) for films or shows.
func (c Client) WatchProviders(ctx context.Context, media, region string) ([]Named, error) {
	var answer struct {
		Results []struct {
			ID   int64  `json:"provider_id"`
			Name string `json:"provider_name"`
		} `json:"results"`
	}
	err := c.get(ctx, "/watch/providers/"+url.PathEscape(media), url.Values{"watch_region": {region}}, &answer)
	out := make([]Named, len(answer.Results))
	for index, one := range answer.Results {
		out[index] = Named{ID: one.ID, Name: one.Name}
	}
	return out, err
}

// Discover reads one page of the discover chart of a kind (MediaTV, MediaMovie).
func (c Client) Discover(ctx context.Context, media string, query DiscoverQuery, page int) (ListPage, error) {
	dateField := "primary_release_date"
	if media == MediaTV {
		dateField = "first_air_date"
	}
	values := url.Values{"page": {strconv.Itoa(page)}, "include_adult": {"false"}, "sort_by": {query.SortBy}}
	if query.MinVotes > 0 {
		values.Set("vote_count.gte", strconv.Itoa(query.MinVotes))
	}
	if query.MaxVotes > 0 {
		values.Set("vote_count.lte", strconv.Itoa(query.MaxVotes))
	}
	if query.MinRating > 0 {
		values.Set("vote_average.gte", strconv.FormatFloat(query.MinRating, 'f', -1, 64))
	}
	if query.Network > 0 {
		values.Set("with_networks", strconv.FormatInt(query.Network, 10))
	}
	if query.Person > 0 {
		values.Set("with_people", strconv.FormatInt(query.Person, 10))
	}
	if query.Company > 0 {
		values.Set("with_companies", strconv.FormatInt(query.Company, 10))
	}
	if query.Provider > 0 {
		values.Set("with_watch_providers", strconv.FormatInt(query.Provider, 10))
		values.Set("watch_region", query.WatchRegion)
	}
	if query.ReleasedFrom != "" {
		values.Set(dateField+".gte", query.ReleasedFrom)
	}
	if query.ReleasedTo != "" {
		values.Set(dateField+".lte", query.ReleasedTo)
	}
	if len(query.WithGenres) > 0 {
		values.Set("with_genres", joinIDs(query.WithGenres, ","))
	}
	if len(query.WithoutGenres) > 0 {
		values.Set("without_genres", joinIDs(query.WithoutGenres, "|"))
	}
	if query.OriginCountry != "" {
		values.Set("with_origin_country", query.OriginCountry)
	}
	if query.Language != "" {
		values.Set("with_original_language", query.Language)
	}
	return c.chartWith(ctx, "/discover/"+url.PathEscape(media), media, values)
}

// joinIDs spells ids the way a discover filter takes them: "," for all of them, "|" for any.
func joinIDs(ids []int64, separator string) string {
	spelled := make([]string, len(ids))
	for index, id := range ids {
		spelled[index] = strconv.FormatInt(id, 10)
	}
	return strings.Join(spelled, separator)
}
