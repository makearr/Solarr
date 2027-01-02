package anilist

import (
	"context"
	"encoding/json"
	"fmt"
)

// The sorts a chart reads by.
const (
	SortTrending   = "TRENDING_DESC"
	SortScore      = "SCORE_DESC"
	SortPopularity = "POPULARITY_DESC"
	SortNewest     = "START_DATE_DESC"
)

// Genres are AniList's fixed genre list.
var Genres = []string{"Action", "Adventure", "Comedy", "Drama", "Ecchi", "Fantasy", "Horror", "Mahou Shoujo", "Mecha", "Music", "Mystery",
	"Psychological", "Romance", "Sci-Fi", "Slice of Life", "Sports", "Supernatural", "Thriller"}

// RowChart is the chart an own row asks for: a genre, years and a minimum score out of 10.
func RowChart(genre string, yearFrom, yearTo int, minRating float64, sort string) ChartQuery {
	chart := ChartQuery{Genre: genre, MinScore: int(minRating*10) - 1, Sort: sort}
	if minRating <= 0 {
		chart.MinScore = 0
	}
	// AniList compares strictly, so the bounds sit one day outside the years.
	if yearFrom > 0 {
		chart.StartedAfter = (yearFrom-1)*10000 + 1231
	}
	if yearTo > 0 {
		chart.StartedBefore = (yearTo+1)*10000 + 101
	}
	return chart
}

// StatusNotYetReleased is AniList's word for an anime that has not begun airing.
const StatusNotYetReleased = "NOT_YET_RELEASED"

const chartQuery = `query($type:MediaType,$page:Int,$perPage:Int,$sort:[MediaSort],$status:MediaStatus,$before:FuzzyDateInt,$notGenres:[String],$minPopularity:Int,$genre:String,$after:FuzzyDateInt,$minScore:Int)` +
	`{Page(page:$page,perPage:$perPage){pageInfo{hasNextPage}media(type:$type,isAdult:false,sort:$sort,status:$status,startDate_lesser:$before,` +
	`genre_not_in:$notGenres,popularity_greater:$minPopularity,genre:$genre,startDate_greater:$after,averageScore_greater:$minScore){` + mediaFields + `}}}`

// ChartQuery picks a chart; zero fields leave their filter off.
type ChartQuery struct {
	Sort   string
	Status string
	// StartedBefore is a date as AniList writes it, YYYYMMDD; 0 for any.
	StartedBefore int
	ExcludeGenres []string
	// Genre is one genre as AniList writes it; StartedAfter and MinScore (0 to 100) narrow further.
	Genre        string
	StartedAfter int
	MinScore     int
	// MinPopularity is the number of lists an anime must be on, so a handful of scores cannot top a chart.
	MinPopularity int
	// Manga reads manga, light novels and one-shots instead of anime.
	Manga bool
	// PerPage is how many entries a page holds, at most SeasonPageSize; 0 asks the most.
	PerPage int
}

// Chart reads one page of anime ranked as the query says; more says another page follows.
func (c Client) Chart(ctx context.Context, chart ChartQuery, page int) (entries []Media, more bool, err error) {
	perPage := SeasonPageSize
	if chart.PerPage > 0 && chart.PerPage < perPage {
		perPage = chart.PerPage
	}
	mediaType := "ANIME"
	if chart.Manga {
		mediaType = "MANGA"
	}
	variables := map[string]any{"type": mediaType, "page": page, "perPage": perPage, "sort": []string{chart.Sort}}
	if chart.Status != "" {
		variables["status"] = chart.Status
	}
	if chart.StartedBefore > 0 {
		variables["before"] = chart.StartedBefore
	}
	if len(chart.ExcludeGenres) > 0 {
		variables["notGenres"] = chart.ExcludeGenres
	}
	if chart.Genre != "" {
		variables["genre"] = chart.Genre
	}
	if chart.StartedAfter > 0 {
		variables["after"] = chart.StartedAfter
	}
	if chart.MinScore > 0 {
		variables["minScore"] = chart.MinScore
	}
	if chart.MinPopularity > 0 {
		variables["minPopularity"] = chart.MinPopularity
	}
	return readPage[Media](ctx, c, "chart "+chart.Sort, chartQuery, variables)
}

// readPage asks for one page of entries; what names the question in an error.
func readPage[T any](ctx context.Context, c Client, what, question string, variables map[string]any) (entries []T, more bool, err error) {
	raw, err := c.ask(ctx, question, variables)
	if err != nil {
		return nil, false, fmt.Errorf("anilist: %s: %w", what, err)
	}
	var answer struct {
		Data struct {
			Page *struct {
				PageInfo struct {
					HasNextPage bool `json:"hasNextPage"`
				} `json:"pageInfo"`
				Media []T `json:"media"`
			} `json:"Page"`
		} `json:"data"`
		Errors []graphQLError `json:"errors"`
	}
	if err := json.Unmarshal(raw, &answer); err != nil {
		return nil, false, fmt.Errorf("anilist: %s: decode: %w", what, err)
	}
	if answer.Data.Page == nil {
		return nil, false, fmt.Errorf("anilist: %s: %s", what, messages(answer.Errors))
	}
	return answer.Data.Page.Media, answer.Data.Page.PageInfo.HasNextPage, nil
}
