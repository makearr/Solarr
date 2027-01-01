package tmdb

import (
	"context"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// Collection is the franchise a movie belongs to, as the movie answer names it.
type Collection struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	PosterPath   string `json:"poster_path"`
	BackdropPath string `json:"backdrop_path"`
}

// MovieCast is one cast entry of a movie.
type MovieCast struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Character   string `json:"character"`
	ProfilePath string `json:"profile_path"`
	Order       int    `json:"order"`
}

// MovieCrew is one crew entry of a movie.
type MovieCrew struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Job         string `json:"job"`
	Department  string `json:"department"`
	ProfilePath string `json:"profile_path"`
}

// Release types of a movie's release dates.
const (
	ReleasePremiere        = 1
	ReleaseTheatricalLimit = 2
	ReleaseTheatrical      = 3
	ReleaseDigital         = 4
	ReleasePhysical        = 5
)

// ReleaseDate is one dated release of a movie in a country.
type ReleaseDate struct {
	Certification string `json:"certification"`
	Type          int    `json:"type"`
	Date          string `json:"release_date"`
	Note          string `json:"note"`
}

// Movie is one film with everything the appended answers carry.
type Movie struct {
	ID               int64   `json:"id"`
	IMDbID           string  `json:"imdb_id"`
	Title            string  `json:"title"`
	OriginalTitle    string  `json:"original_title"`
	Tagline          string  `json:"tagline"`
	Homepage         string  `json:"homepage"`
	Overview         string  `json:"overview"`
	ReleaseDate      string  `json:"release_date"`
	Runtime          int     `json:"runtime"`
	Status           string  `json:"status"`
	OriginalLanguage string  `json:"original_language"`
	Popularity       float64 `json:"popularity"`
	VoteAverage      float64 `json:"vote_average"`
	VoteCount        int     `json:"vote_count"`
	PosterPath       string  `json:"poster_path"`
	BackdropPath     string  `json:"backdrop_path"`
	Genres           []Genre `json:"genres"`
	Companies        []struct {
		ID            int64  `json:"id"`
		Name          string `json:"name"`
		LogoPath      string `json:"logo_path"`
		OriginCountry string `json:"origin_country"`
	} `json:"production_companies"`
	Countries []struct {
		Code string `json:"iso_3166_1"`
		Name string `json:"name"`
	} `json:"production_countries"`
	Collection *Collection `json:"belongs_to_collection"`
	Credits    struct {
		Cast []MovieCast `json:"cast"`
		Crew []MovieCrew `json:"crew"`
	} `json:"credits"`
	ReleaseDates struct {
		Results []struct {
			Country string        `json:"iso_3166_1"`
			Dates   []ReleaseDate `json:"release_dates"`
		} `json:"results"`
	} `json:"release_dates"`
	Keywords struct {
		Keywords []Genre `json:"keywords"`
	} `json:"keywords"`
	Images struct {
		Posters   []Image `json:"posters"`
		Backdrops []Image `json:"backdrops"`
		Logos     []Image `json:"logos"`
	} `json:"images"`
	AlternativeTitles struct {
		Titles []struct {
			Title   string `json:"title"`
			Country string `json:"iso_3166_1"`
		} `json:"titles"`
	} `json:"alternative_titles"`
}

// Certification answers the movie's certification for a country, "US" when asked for none, else the first listed.
func (m Movie) Certification(country string) string {
	for _, wanted := range []string{country, "US"} {
		for _, entry := range m.ReleaseDates.Results {
			if wanted == "" || entry.Country != wanted {
				continue
			}
			for _, date := range entry.Dates {
				if date.Certification != "" {
					return date.Certification
				}
			}
		}
	}
	for _, entry := range m.ReleaseDates.Results {
		for _, date := range entry.Dates {
			if date.Certification != "" {
				return date.Certification
			}
		}
	}
	return ""
}

// ReleaseOfType is the earliest date (yyyy-MM-dd) of a release type in any country, "" when the movie has none.
func (m Movie) ReleaseOfType(kinds ...int) string {
	earliest := ""
	for _, entry := range m.ReleaseDates.Results {
		for _, date := range entry.Dates {
			day, _, _ := strings.Cut(date.Date, "T")
			if day == "" || !slices.Contains(kinds, date.Type) {
				continue
			}
			if earliest == "" || day < earliest {
				earliest = day
			}
		}
	}
	return earliest
}

const movieAppend = "credits,external_ids,release_dates,keywords,images,alternative_titles"

// Movie reads one film by TMDB id with its credits, release dates, keywords, artwork and titles.
func (c Client) Movie(ctx context.Context, id int64) (Movie, error) {
	var movie Movie
	query := url.Values{"append_to_response": {movieAppend}, "include_image_language": {c.imageLanguages()}}
	if err := c.get(ctx, "/movie/"+strconv.FormatInt(id, 10), query, &movie); err != nil {
		return Movie{}, err
	}
	if movie.Overview == "" && c.tongue() != "en-US" {
		movie.Overview = c.englishOverview(ctx, "/movie/"+strconv.FormatInt(id, 10))
	}
	return movie, nil
}

// MovieHit is one film a search found.
type MovieHit struct {
	ID               int64   `json:"id"`
	Title            string  `json:"title"`
	OriginalTitle    string  `json:"original_title"`
	Overview         string  `json:"overview"`
	ReleaseDate      string  `json:"release_date"`
	PosterPath       string  `json:"poster_path"`
	OriginalLanguage string  `json:"original_language"`
	GenreIDs         []int64 `json:"genre_ids"`
}

// SearchPageSize is how many hits TMDB answers per search page.
const SearchPageSize = 20

// SearchMovies finds films by name, narrowed to a release year when one is given; page counts from 1.
func (c Client) SearchMovies(ctx context.Context, term string, year, page int) ([]MovieHit, error) {
	var answer struct {
		Results []MovieHit `json:"results"`
	}
	query := url.Values{"query": {term}, "page": {strconv.Itoa(max(page, 1))}}
	if year > 0 {
		query.Set("year", strconv.Itoa(year))
	}
	err := c.get(ctx, "/search/movie", query, &answer)
	return answer.Results, err
}

// FindMovieByIMDb resolves an IMDb id (tt...) to TMDB's film; ErrNotFound when TMDB maps none.
func (c Client) FindMovieByIMDb(ctx context.Context, imdbID string) (MovieHit, error) {
	var answer struct {
		Results []MovieHit `json:"movie_results"`
	}
	if err := c.get(ctx, "/find/"+url.PathEscape(imdbID), url.Values{"external_source": {"imdb_id"}}, &answer); err != nil {
		return MovieHit{}, err
	}
	if len(answer.Results) == 0 {
		return MovieHit{}, ErrNotFound
	}
	return answer.Results[0], nil
}

// CollectionDetail is a franchise with its films.
type CollectionDetail struct {
	ID           int64      `json:"id"`
	Name         string     `json:"name"`
	Overview     string     `json:"overview"`
	PosterPath   string     `json:"poster_path"`
	BackdropPath string     `json:"backdrop_path"`
	Parts        []MovieHit `json:"parts"`
}

// CollectionNames are the names a franchise carries in other languages.
func (c Client) CollectionNames(ctx context.Context, id int64) ([]LocalName, error) {
	var body struct {
		Translations []struct {
			Language string `json:"iso_639_1"`
			Data     struct {
				Title string `json:"title"`
			} `json:"data"`
		} `json:"translations"`
	}
	if err := c.get(ctx, "/collection/"+strconv.FormatInt(id, 10)+"/translations", nil, &body); err != nil {
		return nil, err
	}
	var names []LocalName
	for _, translation := range body.Translations {
		if translation.Data.Title != "" {
			names = append(names, LocalName{Name: translation.Data.Title, Language: translation.Language})
		}
	}
	return names, nil
}

// MovieTitles are the other names a film goes by: its alternative titles and its translated ones.
func (c Client) MovieTitles(ctx context.Context, id int64) ([]string, error) {
	var answer struct {
		Alternative struct {
			Titles []struct {
				Title string `json:"title"`
			} `json:"titles"`
		} `json:"alternative_titles"`
		Translations struct {
			Translations []struct {
				Data struct {
					Title string `json:"title"`
				} `json:"data"`
			} `json:"translations"`
		} `json:"translations"`
	}
	query := url.Values{"append_to_response": {"alternative_titles,translations"}}
	if err := c.get(ctx, "/movie/"+strconv.FormatInt(id, 10), query, &answer); err != nil {
		return nil, err
	}
	var titles []string
	for _, other := range answer.Alternative.Titles {
		titles = append(titles, other.Title)
	}
	for _, translation := range answer.Translations.Translations {
		if translation.Data.Title != "" {
			titles = append(titles, translation.Data.Title)
		}
	}
	return titles, nil
}

// LocalName is a name and the language it is in.
type LocalName struct{ Name, Language string }

// Collection reads one franchise by TMDB id.
func (c Client) Collection(ctx context.Context, id int64) (CollectionDetail, error) {
	var collection CollectionDetail
	if err := c.get(ctx, "/collection/"+strconv.FormatInt(id, 10), nil, &collection); err != nil {
		return CollectionDetail{}, err
	}
	return collection, nil
}
