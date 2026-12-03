package remoteimage

import (
	"context"
	"sync"
	"time"

	"github.com/makearr/Solarr/internal/platform/clock"
)

// Backfill is the cache as background fills use it: a download starts at most once per Gap, however many fills run, so
// they take a fixed share of the image hosts' request rate and leave the rest to the viewer. A picture already kept costs nothing.
type Backfill struct {
	Cache *Cache
	Gap   time.Duration
	Clock clock.Clock

	mu   sync.Mutex
	next time.Time
}

// Stored says the address is in the kept store.
func (b *Backfill) Stored(address string) bool { return b.Cache.Stored(address) }

// Cached says the address is in the evictable cache.
func (b *Backfill) Cached(address string) bool { return b.Cache.Cached(address) }

// Adopt is Cache.Adopt, paced.
func (b *Backfill) Adopt(ctx context.Context, address string) (string, error) {
	if b.Cache.Stored(address) {
		return Key(address), nil
	}
	if err := b.wait(ctx); err != nil {
		return "", err
	}
	return b.Cache.Adopt(ctx, address)
}

// Ensure is Cache.Ensure, paced.
func (b *Backfill) Ensure(ctx context.Context, address string) (string, error) {
	if b.Cache.Cached(address) || b.Cache.Stored(address) {
		return Key(address), nil
	}
	if err := b.wait(ctx); err != nil {
		return "", err
	}
	return b.Cache.Ensure(ctx, address)
}

// wait reserves the next start slot and sleeps until it.
func (b *Backfill) wait(ctx context.Context) error {
	return b.Clock.Sleep(ctx, b.reserve(b.Clock.Now()))
}

// reserve hands out the next start slot and answers how long from now it is.
func (b *Backfill) reserve(now time.Time) time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()
	slot := b.next
	if slot.Before(now) {
		slot = now
	}
	b.next = slot.Add(b.Gap)
	return slot.Sub(now)
}
