package library

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// The kinds of thing whose other names are read once more.
const (
	BacklogWork  = "work"
	BacklogLabel = "label"
)

// BacklogItem is one work or label whose other names have not been read yet.
type BacklogItem struct {
	Entity     string
	ID         int64
	MediaType  string
	CategoryID int64
	// ExternalID is the label's id at its provider.
	ExternalID string
}

// AliasBacklog is the list the slow fill works through.
type AliasBacklog struct{ store *store.Store }

// NewAliasBacklog reads and writes the list in store.
func NewAliasBacklog(store *store.Store) AliasBacklog { return AliasBacklog{store: store} }

// Due lists at most limit items that may be read now.
func (b AliasBacklog) Due(ctx context.Context, now time.Time, limit int) ([]BacklogItem, error) {
	rows, err := librarydb.New(b.store.Read()).ListAliasBacklog(ctx, librarydb.ListAliasBacklogParams{NotBefore: now.Unix(), Limit: int64(limit)})
	if err != nil {
		return nil, fmt.Errorf("library: alias backlog: %w", err)
	}
	items := make([]BacklogItem, len(rows))
	for index, row := range rows {
		items[index] = BacklogItem{Entity: row.Entity, ID: row.EntityID, MediaType: row.MediaType, CategoryID: row.CategoryID, ExternalID: row.ExternalID}
	}
	return items, nil
}

// Done takes an item off the list.
func (b AliasBacklog) Done(ctx context.Context, item BacklogItem) error {
	return b.write(ctx, item, func(ctx context.Context, queries *librarydb.Queries) error {
		return queries.DropAliasBacklog(ctx, librarydb.DropAliasBacklogParams{Entity: item.Entity, EntityID: item.ID})
	})
}

// PutOff leaves an item on the list until then.
func (b AliasBacklog) PutOff(ctx context.Context, item BacklogItem, until time.Time) error {
	return b.write(ctx, item, func(ctx context.Context, queries *librarydb.Queries) error {
		return queries.PutOffAliasBacklog(ctx, librarydb.PutOffAliasBacklogParams{NotBefore: until.Unix(), Entity: item.Entity, EntityID: item.ID})
	})
}

func (b AliasBacklog) write(ctx context.Context, item BacklogItem, apply func(context.Context, *librarydb.Queries) error) error {
	err := b.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return apply(ctx, librarydb.New(tx))
	})
	if err != nil {
		return fmt.Errorf("library: alias backlog %s %d: %w", item.Entity, item.ID, err)
	}
	return nil
}
