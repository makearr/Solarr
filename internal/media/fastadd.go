package media

import (
	"context"
	"slices"
	"sync"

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

type createdWorksKey struct{}

// CreatedWorks are the works the adds under one context stored for the first time, so a caller that was handed only an id
// can still tell whether it created the work.
type CreatedWorks struct {
	mutex sync.Mutex
	ids   map[int64]bool
}

// WithCreatedWorks makes AddFast under ctx record the works it creates.
func WithCreatedWorks(ctx context.Context) (context.Context, *CreatedWorks) {
	watch := &CreatedWorks{ids: map[int64]bool{}}
	return context.WithValue(ctx, createdWorksKey{}, watch), watch
}

// Created says whether an add under the context stored the work.
func (c *CreatedWorks) Created(workID int64) bool {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	return c.ids[workID]
}

// NoteCreated records a work stored for the first time, for an add that does not go through AddFast.
func NoteCreated(ctx context.Context, workID int64) {
	if watch, ok := ctx.Value(createdWorksKey{}).(*CreatedWorks); ok {
		watch.mutex.Lock()
		watch.ids[workID] = true
		watch.mutex.Unlock()
	}
}

// AddFast is the one way an import, scan or lookup adds a work: the add asks only the fast providers, and a work it
// created is enriched afterwards by the slow ones through enrich (nil enriches nothing). add answers the work, whether it
// stored it, and a failure.
func AddFast(ctx context.Context, enrich func(ctx context.Context, workID int64), add func(ctx context.Context) (workID int64, created bool, err error)) (int64, bool, error) {
	workID, created, err := add(WithFastAdd(ctx))
	if err != nil || workID == 0 || !created {
		return workID, created, err
	}
	NoteCreated(ctx, workID)
	if enrich != nil {
		enrich(ctx, workID)
	}
	return workID, created, nil
}
