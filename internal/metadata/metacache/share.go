package metacache

import (
	"context"
	"time"
)

// Sharing is what paired instances offer the cache: their answers, and knowledge of what this one is fetching.
type Sharing interface {
	// Ask answers a peer's entry no older than maxAge; zero is any age.
	Ask(ctx context.Context, kind, externalID string, maxAge time.Duration) (Entry, bool)
	// Fetching marks a key as being asked of its provider until the returned function is called.
	Fetching(kind, externalID string) (done func())
}

// Sharing answers the cache with shared as its peers; nil is none.
func (c Cache) Sharing(shared Sharing) Cache {
	c.share = shared
	return c
}

// Borrow is what to do on a miss, before asking the provider: a peer's answer is kept with its own age and returned, else
// the key is marked as being fetched until done is called. Without peers it does nothing.
func (c Cache) Borrow(ctx context.Context, kind, externalID string, maxAge time.Duration) (entry Entry, found bool, done func()) {
	done = func() {}
	if c.share == nil {
		return Entry{}, false, done
	}
	if entry, found = c.share.Ask(ctx, kind, externalID, maxAge); found {
		// A failed write only costs asking again.
		_ = c.Set(ctx, kind, externalID, entry)
		return entry, true, done
	}
	return Entry{}, false, c.share.Fetching(kind, externalID)
}

// Peek is Get without counting a lookup: a paired instance's question is not one of this instance's.
func (c Cache) Peek(ctx context.Context, kind, externalID string) (Entry, error) {
	c.Lookups = nil
	return c.Get(ctx, kind, externalID)
}
