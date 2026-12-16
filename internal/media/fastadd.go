package media

import (
	"context"
	"slices"

	"github.com/makearr/Solarr/internal/db/settings"
)

type fastAddKey struct{}

// WithFastAdd marks an add in progress: a fetch under it asks only the providers that answer quickly, and the work's
// enrich job asks the slow ones afterwards.
func WithFastAdd(ctx context.Context) context.Context {
	return context.WithValue(ctx, fastAddKey{}, true)
}

// slowSources are the providers that only add ratings, ids and links to a work another provider already named: a
// combined Wikidata query took 13 s on average, and a 429 from it pauses the whole add.
var slowSources = []string{settings.SourceWikidata, settings.MovieSourceMDBList, settings.MovieSourceOMDb}

// FastAddOrder is the providers an add asks now: order without the slow ones when ctx is an add. An order that holds
// nothing else is kept whole, for a work needs one provider to name it.
func FastAddOrder(ctx context.Context, order []string) []string {
	if marked, _ := ctx.Value(fastAddKey{}).(bool); !marked {
		return order
	}
	fast := make([]string, 0, len(order))
	for _, name := range order {
		if !slices.Contains(slowSources, name) {
			fast = append(fast, name)
		}
	}
	if len(fast) == 0 {
		return order
	}
	return fast
}
