package wikidata

import (
	"context"
	"slices"
	"time"

	"github.com/makearr/Solarr/internal/platform/httpx"
	"github.com/makearr/Solarr/internal/platform/parallel"
)

// coalesceTimeout bounds one combined read, which no single caller's context may end.
const coalesceTimeout = 3 * time.Minute

// factBatch is one facts query in the making: the works asked for while the query before it was under way.
type factBatch struct {
	ids []string
	// priority is the most urgent of its callers'.
	priority httpx.Priority
	done     chan struct{}
	facts    map[string]WorkFacts
	err      error
}

// read answers facts by combining callers: Wikidata allows about one request a second, and a scan asks one work at a
// time from many places at once. One query of a kind runs at a time; what is asked meanwhile goes out together in the next.
func (c *Cached) read(ctx context.Context, kind FactKind, ids []string) (map[string]WorkFacts, error) {
	if len(ids) >= factsPerQuery {
		return c.fetcher.FactsOf(ctx, kind, ids)
	}
	key := c.cacheKey(kind, "")
	priority := httpx.PriorityFrom(ctx)

	c.mu.Lock()
	queue := c.queued[key]
	var batch *factBatch
	if last := len(queue) - 1; last >= 0 && len(queue[last].ids)+len(ids) <= factsPerQuery {
		batch = queue[last]
	} else {
		batch = &factBatch{priority: priority, done: make(chan struct{})}
		c.queued[key] = append(queue, batch)
	}
	for _, id := range ids {
		if !slices.Contains(batch.ids, id) {
			batch.ids = append(batch.ids, id)
		}
	}
	batch.priority = min(batch.priority, priority)
	if !c.reading[key] {
		c.reading[key] = true
		go c.drain(context.WithoutCancel(ctx), key, kind)
	}
	c.mu.Unlock()

	select {
	case <-batch.done:
		return batch.facts, batch.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// drain sends the queued batches of one kind one after another until none is left.
func (c *Cached) drain(ctx context.Context, key string, kind FactKind) {
	for {
		c.mu.Lock()
		queue := c.queued[key]
		if len(queue) == 0 {
			c.reading[key] = false
			c.mu.Unlock()
			return
		}
		batch := queue[0]
		c.queued[key] = queue[1:]
		c.mu.Unlock()

		bounded, cancel := context.WithTimeout(httpx.WithPriority(ctx, batch.priority), coalesceTimeout)
		batch.err = parallel.Protect(func() (err error) {
			batch.facts, err = c.fetcher.FactsOf(bounded, kind, batch.ids)
			return err
		})
		cancel()
		close(batch.done)
	}
}
