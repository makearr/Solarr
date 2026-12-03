package remoteimage

import (
	"context"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/makearr/Solarr/internal/platform/clock"
)

// Backfill is the cache as background fills use it: a download from one host starts at most once per that host's gap,
// however many fills run, so they take half of each host's request rate and leave the rest to the viewer. A picture
// already kept costs nothing.
type Backfill struct {
	Cache *Cache
	// GapFor is the least time between two background downloads from a host: twice the host's own interval.
	GapFor func(host string) time.Duration
	Clock  clock.Clock

	mu   sync.Mutex
	next map[string]time.Time
}

// Wait holds a background download of the address until its host's next slot; for fills that fetch by themselves.
func (b *Backfill) Wait(ctx context.Context, address string) error {
	return b.Clock.Sleep(ctx, b.reserve(HostOf(address), b.Clock.Now()))
}

// HostOf is the host of an address, empty when it has none.
func HostOf(address string) string {
	parsed, err := url.Parse(address)
	if err != nil {
		return ""
	}
	return strings.ToLower(parsed.Hostname())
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
	if err := b.Wait(ctx, address); err != nil {
		return "", err
	}
	return b.Cache.Adopt(ctx, address)
}

// Ensure is Cache.Ensure, paced.
func (b *Backfill) Ensure(ctx context.Context, address string) (string, error) {
	if b.Cache.Cached(address) || b.Cache.Stored(address) {
		return Key(address), nil
	}
	if err := b.Wait(ctx, address); err != nil {
		return "", err
	}
	return b.Cache.Ensure(ctx, address)
}

// reserve hands out the host's next start slot and answers how long from now it is.
func (b *Backfill) reserve(host string, now time.Time) time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.next == nil {
		b.next = map[string]time.Time{}
	}
	slot := b.next[host]
	if slot.Before(now) {
		slot = now
	}
	b.next[host] = slot.Add(b.GapFor(host))
	return slot.Sub(now)
}
