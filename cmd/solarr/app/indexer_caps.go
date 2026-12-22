package app

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	"github.com/makearr/Solarr/internal/acquiring/indexer"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// indexerCapsTTL is how long an indexer's music-search parameters are trusted before t=caps is
// asked again; one request a day per indexer.
const indexerCapsTTL = 24 * time.Hour

type capsKey struct {
	indexerID int64
	search    string
}

type indexerCapsEntry struct {
	baseURL   string
	params    []string
	missing   bool
	fetchedAt time.Time
}

// indexerCapsCache remembers what each indexer's music search accepts, so a search skips the
// structured query an indexer cannot answer (2026-09-29).
type indexerCapsCache struct {
	mu      sync.Mutex
	clock   clock.Clock
	entries map[capsKey]indexerCapsEntry
}

func newIndexerCapsCache(cl clock.Clock) *indexerCapsCache {
	return &indexerCapsCache{clock: cl, entries: map[capsKey]indexerCapsEntry{}}
}

// searchParams answers the cached parameters, asking the indexer when they are missing, stale or for another address;
// nil when it cannot say, so the search sends everything as before. missing is caps that say it has no such search.
func (c *indexerCapsCache) searchParams(ctx context.Context, indexerID int64, baseURL string, client indexer.Driver, search string) (params []string, missing bool) {
	now := c.clock.Now()
	key := capsKey{indexerID, search}
	c.mu.Lock()
	entry, found := c.entries[key]
	c.mu.Unlock()
	if found && entry.baseURL == baseURL && now.Sub(entry.fetchedAt) < indexerCapsTTL {
		return entry.params, entry.missing
	}
	caps, err := client.Capabilities(ctx)
	if err != nil {
		return nil, false
	}
	// Caps that list no search at all say nothing about one kind of it.
	function, ok := caps.Search[search]
	entry = indexerCapsEntry{baseURL: baseURL, missing: ok && !function.Available && caps.Search["search"].Available, fetchedAt: now}
	if function.Available {
		entry.params = append([]string{}, function.SupportedParams...)
	}
	c.mu.Lock()
	c.entries[key] = entry
	c.mu.Unlock()
	return entry.params, entry.missing
}

// capsRefreshAfter is how old the stored categories of an indexer get before they are read again.
const capsRefreshAfter = 7 * 24 * time.Hour

// categoriesFor returns the categories to search an indexer in for a root's media type from stored capabilities (re-read when missing or old); ask is false when the indexer lists none for the type or is unreadable.
func (p *process) categoriesFor(ctx context.Context, found settings.Indexer, client indexer.Driver, root int) (ids []int, ask, unreadable bool) {
	listed, readable := p.storedCategories(ctx, found, client)
	if !readable {
		return nil, false, true
	}
	if len(listed) == 0 {
		return nil, true, false
	}
	ids = indexer.CategoriesIn(listed, root)
	return ids, len(ids) > 0, false
}

// storedCategories reads the categories kept on the indexer, refreshing them through its t=caps when missing or old.
func (p *process) storedCategories(ctx context.Context, found settings.Indexer, client indexer.Driver) ([]indexer.Category, bool) {
	now := clock.NewSystem().Now()
	stale := found.CategoriesJSON == "" || found.CapsFetchedAt == nil || now.Sub(time.Unix(*found.CapsFetchedAt, 0)) > capsRefreshAfter
	if stale {
		if caps, err := client.Capabilities(ctx); err == nil {
			if encoded, err := json.Marshal(caps); err == nil {
				if err := p.cache.SetIndexerCaps(ctx, found.ID, string(encoded), now.Unix()); err != nil {
					p.logger.Warn("indexer capabilities not stored", slog.Int64("indexer_id", found.ID), slog.Any("error", err))
				}
			}
			return caps.Categories, true
		}
	}
	if found.CategoriesJSON == "" {
		return nil, false
	}
	var caps indexer.Capabilities
	if err := json.Unmarshal([]byte(found.CategoriesJSON), &caps); err != nil {
		return nil, false
	}
	return caps.Categories, true
}
