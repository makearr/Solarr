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
	} `json:"search"`
}

// NamesSpelt are the labels that are the term written with spaces and marks ("xmen" finds "X-Men"); an item that only
// has the term as another name, such as a gene, says nothing about how it is spelt.
func (f Fetcher) NamesSpelt(ctx context.Context, term string) ([]string, error) {
	query := url.Values{"action": {"wbsearchentities"}, "search": {term}, "language": {"en"}, "type": {"item"}, "limit": {"7"}, "format": {"json"}}
	var answer searchResponse
	if err := getJSON(ctx, f.wikidataClient, "https://www.wikidata.org/w/api.php?"+query.Encode(), &answer); err != nil {
		return nil, fmt.Errorf("wikidata: names spelt %q: %w", term, err)
	}
	wanted := titlekey.Fold(term, titlekey.Compact)
	var names []string
	for _, hit := range answer.Search {
		if wanted != "" && titlekey.Fold(hit.Label, titlekey.Compact) == wanted && !slices.Contains(names, hit.Label) {
			names = append(names, hit.Label)
		}
	}
	return names, nil
}
