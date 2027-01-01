package wikidata

import (
	"context"
	"fmt"
	"net/url"
	"slices"

	"github.com/makearr/Solarr/internal/identify/titlekey"
)

type searchResponse struct {
	Search []struct {
		Label string `json:"label"`
		Match struct {
			Text string `json:"text"`
		} `json:"match"`
	} `json:"search"`
}

// NamesSpelt are the labels of the items one of whose names is the term written without its spaces and marks
// ("xmen" finds "X-Men"); hits that only begin with it are left out.
func (f Fetcher) NamesSpelt(ctx context.Context, term string) ([]string, error) {
	query := url.Values{"action": {"wbsearchentities"}, "search": {term}, "language": {"en"}, "type": {"item"}, "limit": {"7"}, "format": {"json"}}
	var answer searchResponse
	if err := getJSON(ctx, f.wikidataClient, "https://www.wikidata.org/w/api.php?"+query.Encode(), &answer); err != nil {
		return nil, fmt.Errorf("wikidata: names spelt %q: %w", term, err)
	}
	wanted := titlekey.Fold(term, titlekey.Compact)
	var names []string
	for _, hit := range answer.Search {
		if wanted != "" && titlekey.Fold(hit.Match.Text, titlekey.Compact) == wanted && !slices.Contains(names, hit.Label) {
			names = append(names, hit.Label)
		}
	}
	return names, nil
}
