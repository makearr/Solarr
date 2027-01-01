package tmdb

import (
	"context"
	"net/url"
	"strconv"
)

// SeriesTitles are the other names a series goes by: its own in its own language, alternative and translated ones.
// TMDB leaves the translated name empty for the original language.
func (c Client) SeriesTitles(ctx context.Context, id int64) ([]string, error) {
	var answer struct {
		OriginalName string `json:"original_name"`
		Alternative  struct {
			Results []struct {
				Title string `json:"title"`
			} `json:"results"`
		} `json:"alternative_titles"`
		Translations struct {
			Translations []struct {
				Data struct {
					Name string `json:"name"`
				} `json:"data"`
			} `json:"translations"`
		} `json:"translations"`
	}
	query := url.Values{"append_to_response": {"alternative_titles,translations"}}
	if err := c.get(ctx, "/tv/"+strconv.FormatInt(id, 10), query, &answer); err != nil {
		return nil, err
	}
	titles := []string{answer.OriginalName}
	for _, other := range answer.Alternative.Results {
		titles = append(titles, other.Title)
	}
	for _, translation := range answer.Translations.Translations {
		if translation.Data.Name != "" {
			titles = append(titles, translation.Data.Name)
		}
	}
	return titles, nil
}
