package library

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// TagCounts repairs the per-library tag counts the library's triggers keep (category_tag_count).
type TagCounts struct {
	store *store.Store
}

// NewTagCounts builds it over an open library store.
func NewTagCounts(opened *store.Store) TagCounts {
	return TagCounts{store: opened}
}

// TagCountDrift is one kept count the sweep found wrong: Was kept, Now counted.
type TagCountDrift struct {
	CategoryID int64
	TagID      int64
	Was        int64
	Now        int64
}

// tagCountChunk bounds one write transaction of the sweep.
const tagCountChunk = 200

// Reconcile counts each library's tags afresh and corrects the kept counts that differ, then drops the empty ones.
func (c TagCounts) Reconcile(ctx context.Context) ([]TagCountDrift, error) {
	categories, err := librarydb.New(c.store.Read()).ListTagCountCategories(ctx)
	if err != nil {
		return nil, fmt.Errorf("library: tag count libraries: %w", err)
	}
	var drifts []TagCountDrift
	for _, categoryID := range categories {
		found, err := c.driftIn(ctx, categoryID)
		if err != nil {
			return drifts, err
		}
		for start := 0; start < len(found); start += tagCountChunk {
			chunk := found[start:min(start+tagCountChunk, len(found))]
			if err := c.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
				queries := librarydb.New(tx)
				for _, drift := range chunk {
					if err := queries.AdjustCategoryTagCount(ctx, librarydb.AdjustCategoryTagCountParams{
						CategoryID: drift.CategoryID, TagID: drift.TagID, Difference: drift.Now - drift.Was,
					}); err != nil {
						return err
					}
				}
				return nil
			}); err != nil {
				return drifts, fmt.Errorf("library: correct tag counts of library %d: %w", categoryID, err)
			}
		}
		drifts = append(drifts, found...)
	}
	for {
		var dropped int64
		if err := c.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
			dropped, err = librarydb.New(tx).DeleteEmptyCategoryTagCounts(ctx, tagCountChunk)
			return err
		}); err != nil {
			return drifts, fmt.Errorf("library: drop empty tag counts: %w", err)
		}
		if dropped < tagCountChunk {
			return drifts, nil
		}
	}
}

// driftIn compares one library's kept counts with a fresh count read in the same snapshot.
func (c TagCounts) driftIn(ctx context.Context, categoryID int64) ([]TagCountDrift, error) {
	tx, err := c.store.Read().BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("library: tag counts of library %d: %w", categoryID, err)
	}
	defer func() { _ = tx.Rollback() }()
	queries := librarydb.New(tx)
	counted, err := queries.CountTagWorksInCategory(ctx, categoryID)
	if err != nil {
		return nil, fmt.Errorf("library: count tags of library %d: %w", categoryID, err)
	}
	kept, err := queries.ListKeptTagCountsOfCategory(ctx, categoryID)
	if err != nil {
		return nil, fmt.Errorf("library: kept tag counts of library %d: %w", categoryID, err)
	}
	now := make(map[int64]int64, len(counted))
	for _, row := range counted {
		now[row.TagID] = row.Works
	}
	var drifts []TagCountDrift
	for _, row := range kept {
		if now[row.TagID] != row.Works {
			drifts = append(drifts, TagCountDrift{CategoryID: categoryID, TagID: row.TagID, Was: row.Works, Now: now[row.TagID]})
		}
		delete(now, row.TagID)
	}
	for _, row := range counted {
		if works, missing := now[row.TagID]; missing {
			drifts = append(drifts, TagCountDrift{CategoryID: categoryID, TagID: row.TagID, Now: works})
		}
	}
	return drifts, nil
}
