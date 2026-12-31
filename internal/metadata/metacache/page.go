package metacache

import (
	"context"
	"fmt"
	"time"

	"github.com/makearr/Solarr/internal/db/store/gen/metadatadb"
)

// Place is how far a page read of the cache has come; the zero value is its start.
type Place struct {
	FetchedAt        int64
	Kind, ExternalID string
}

// Kept is one entry with its key.
type Kept struct {
	Kind, ExternalID string
	Entry
}

// After reads up to limit entries fetched after the place, oldest first.
func (c Cache) After(ctx context.Context, place Place, limit int64) ([]Kept, error) {
	rows, err := metadatadb.New(c.store.Read()).ListCachedMetadataAfter(ctx, metadatadb.ListCachedMetadataAfterParams{
		FetchedAt: place.FetchedAt, Kind: place.Kind, ExternalID: place.ExternalID, Page: limit,
	})
	if err != nil {
		return nil, fmt.Errorf("metacache: entries after %d: %w", place.FetchedAt, err)
	}
	kept := make([]Kept, len(rows))
	for at, row := range rows {
		kept[at] = Kept{Kind: row.Kind, ExternalID: row.ExternalID, Entry: Entry{Source: row.Source, Body: row.Body, FetchedAt: time.Unix(row.FetchedAt, 0)}}
	}
	return kept, nil
}
