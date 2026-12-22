package app

import (
	"context"
	"testing"

	"github.com/makearr/Solarr/internal/acquiring/indexer"
	"github.com/makearr/Solarr/internal/platform/clock"
)

type capsOnly struct {
	indexer.Driver
	caps indexer.Capabilities
}

func (c capsOnly) Capabilities(context.Context) (indexer.Capabilities, error) { return c.caps, nil }

// Caps that list searches but not this one say it is missing; caps that list none say nothing.
func TestIndexerCaps_SayASearchIsMissingOnlyWhereTheyListSearches(t *testing.T) {
	for name, test := range map[string]struct {
		functions map[string][]string
		missing   bool
		params    int
	}{
		"lacks music":  {map[string][]string{"search": {"q"}}, true, 0},
		"has music":    {map[string][]string{"search": {"q"}, "music-search": {"q", "artist"}}, false, 2},
		"says nothing": {map[string][]string{}, false, 0},
	} {
		cache := newIndexerCapsCache(clock.NewFakeAtEpoch())
		client := capsOnly{caps: indexer.StaticCaps(test.functions)}
		for range 2 { // the second answer is the remembered one
			params, missing := cache.searchParams(t.Context(), 1, "http://indexer.test", client, "music-search")
			if missing != test.missing || len(params) != test.params {
				t.Errorf("%s: params %v, missing %v", name, params, missing)
			}
		}
	}
}
