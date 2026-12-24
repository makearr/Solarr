package library

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// RebuildDerived fills title search, the sort keys and the tag counts anew; the counters have sweeps of their own.
// It is for a database no one else is using yet.
func RebuildDerived(ctx context.Context, opened *store.Store) error {
	err := opened.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		for _, step := range []func(context.Context) error{
			queries.ClearTitleSearch, queries.IndexWorkTitles, queries.IndexOtherWorkTitles, queries.IndexPartTitles,
			queries.IndexOtherPartTitles, queries.ClearWorkSortKeys, queries.FillWorkSortKeys,
			queries.ClearCategoryTagCounts, queries.FillCategoryTagCounts, queries.ClearWorkWriteDigests,
		} {
			if err := step(ctx); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("library: rebuild derived tables: %w", err)
	}
	return nil
}
