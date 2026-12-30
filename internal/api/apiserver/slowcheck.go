package apiserver

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/makearr/Solarr/internal/platform/parallel"
)

// slowCheckStale is how old a cached answer gets before a read recomputes it in the background.
const slowCheckStale = 15 * time.Minute

// slowCheckLimit bounds one computation; a library too large for it keeps its last answer.
const slowCheckLimit = 10 * time.Minute

// slowChecks keeps the last answer of a check that reads a whole library (minutes on a large one) per library id and
// recomputes it in the background, one library at a time: a read never waits for the computation.
type slowChecks[T any] struct {
	name    string
	compute func(ctx context.Context, id int64) (T, error)
	now     func() time.Time
	run     context.Context
	logger  *slog.Logger
	// load and save keep answers across restarts; both nil for a check that is only held in memory.
	load func(ctx context.Context, id int64) (T, time.Time, bool, error)
	save func(ctx context.Context, id int64, value T, at time.Time) error

	mu      sync.Mutex
	entries map[int64]*slowCheck[T]
	queue   []int64
	working bool
}

type slowCheck[T any] struct {
	value   T
	at      time.Time
	has     bool
	failed  bool
	pending bool
}

// slowCheckAnswer is what a read gets: the last value, when it was computed, and whether a newer one is on its way.
type slowCheckAnswer[T any] struct {
	Value    T
	At       time.Time
	Has      bool
	Checking bool
	Failed   bool
}

func newSlowChecks[T any](run context.Context, name string, logger *slog.Logger, now func() time.Time, compute func(ctx context.Context, id int64) (T, error)) *slowChecks[T] {
	return &slowChecks[T]{name: name, compute: compute, now: now, run: run, logger: logger, entries: map[int64]*slowCheck[T]{}}
}

// Get answers at once from the cache; a missing, stale or explicitly refreshed entry is queued for recomputation.
func (c *slowChecks[T]) Get(id int64, refresh bool) slowCheckAnswer[T] {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry := c.entries[id]
	if entry == nil {
		entry = &slowCheck[T]{}
		c.entries[id] = entry
	}
	if !entry.pending {
		c.adopt(id, entry)
	}
	unread := !entry.has && !entry.failed
	if !entry.pending && (refresh || unread || c.now().Sub(entry.at) > slowCheckStale) {
		c.enqueue(id, entry)
	}
	return slowCheckAnswer[T]{Value: entry.value, At: entry.at, Has: entry.has, Checking: entry.pending, Failed: entry.failed}
}

// adopt takes the stored answer when it is newer than the held one; it must hold c.mu.
func (c *slowChecks[T]) adopt(id int64, entry *slowCheck[T]) {
	if c.load == nil {
		return
	}
	value, at, found, err := c.load(c.run, id)
	if err != nil {
		c.logger.Warn("a stored library check could not be read", "check", c.name, "library_id", id, "error", err)
		return
	}
	if found && (!entry.has || at.After(entry.at)) {
		entry.value, entry.at, entry.has, entry.failed = value, at, true, false
	}
}

// Edit changes the cached value in place, so a write shows at once without a recomputation; no-op for a library never checked.
func (c *slowChecks[T]) Edit(change func(value *T)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, entry := range c.entries {
		if entry.has {
			change(&entry.value)
		}
	}
}

// enqueue must hold c.mu.
func (c *slowChecks[T]) enqueue(id int64, entry *slowCheck[T]) {
	entry.pending = true
	c.queue = append(c.queue, id)
	if c.working {
		return
	}
	c.working = true
	go c.work()
}

func (c *slowChecks[T]) work() {
	for {
		c.mu.Lock()
		if len(c.queue) == 0 || c.run.Err() != nil {
			c.working = false
			c.mu.Unlock()
			return
		}
		id := c.queue[0]
		c.queue = c.queue[1:]
		c.mu.Unlock()

		var value T
		err := parallel.Protect(func() error {
			limited, cancel := context.WithTimeout(c.run, slowCheckLimit)
			defer cancel()
			var computeErr error
			value, computeErr = c.compute(limited, id)
			return computeErr
		})

		if err == nil && c.save != nil {
			if saveErr := c.save(c.run, id, value, c.now()); saveErr != nil {
				c.logger.Warn("a library check could not be stored", "check", c.name, "library_id", id, "error", saveErr)
			}
		}

		c.mu.Lock()
		entry := c.entries[id]
		entry.pending = false
		if err != nil {
			entry.failed, entry.at = true, c.now()
			c.logger.Warn("a library check could not be computed", "check", c.name, "library_id", id, "error", err)
		} else {
			entry.value, entry.at, entry.has, entry.failed = value, c.now(), true, false
		}
		c.mu.Unlock()
	}
}
