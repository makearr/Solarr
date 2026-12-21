package library_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// createDesiredInCategory is createDesired with an explicit category, for tests of
// per-category scoping -- createDesired itself always uses
// category 1, which every other test in this package already depends on.
func createDesiredInCategory(t *testing.T, opened *store.Store, workID, categoryID int64) librarydb.DesiredItem {
	t.Helper()
	var item librarydb.DesiredItem
	write(t, opened, func(ctx context.Context, q *librarydb.Queries) error {
		row, err := q.CreateDesiredItem(ctx, librarydb.CreateDesiredItemParams{
			WorkID: workID, CategoryID: categoryID, ProfileID: 1, Monitored: 1,
			Dirty:            1,
			SatisfactionKind: "SINGLE",
			RequiredCount:    sql.NullInt64{Int64: 1, Valid: true},
			State:            "MISSING",
		})
		item = row
		return err
	})
	return item
}

func correctionFor(corrections []library.Correction, metric string) (library.Correction, bool) {
	for _, c := range corrections {
		if c.Metric == metric {
			return c, true
		}
	}
	return library.Correction{}, false
}

// A copy into another library must not take the id of a desired item that was deleted last.
func TestCopyWorkItemsToCategory_NeverReusesADeletedItemID(t *testing.T) {
	opened, queries := newLibrary(t)
	kept := createWork(t, opened, "music", "Invented Album")
	other := createWork(t, opened, "music", "Other Album")
	original := createDesiredInCategory(t, opened, kept.ID, 1)
	doomed := createDesiredInCategory(t, opened, other.ID, 1)
	write(t, opened, func(ctx context.Context, q *librarydb.Queries) error {
		return q.DeleteDesiredItemsForWork(ctx, other.ID)
	})

	var copied int64
	write(t, opened, func(ctx context.Context, q *librarydb.Queries) error {
		rows, err := q.CopyWorkItemsToCategory(ctx, librarydb.CopyWorkItemsToCategoryParams{
			ToCategoryID: 2, ProfileID: 1, WorkID: kept.ID, FromCategoryID: 1,
		})
		copied = rows
		return err
	})
	if copied != 1 {
		t.Fatalf("copied %d items, want 1", copied)
	}
	items, err := queries.ListDesiredItemsForWork(t.Context(), kept.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		if item.ID == doomed.ID {
			t.Errorf("the copy took id %d, a desired item deleted before it (original %d)", item.ID, original.ID)
		}
	}
}
