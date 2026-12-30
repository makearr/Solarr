package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// CheckResults keeps the last answer of each library's "wrong library" check.
type CheckResults struct{ store *store.Store }

// NewCheckResults returns the check results held in opened.
func NewCheckResults(opened *store.Store) CheckResults { return CheckResults{store: opened} }

// Get answers the stored result of a library and when it was made; false when it was never checked.
func (c CheckResults) Get(ctx context.Context, categoryID int64) ([]byte, time.Time, bool, error) {
	row, err := librarydb.New(c.store.Read()).GetLibraryCheck(ctx, categoryID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, time.Time{}, false, nil
	}
	if err != nil {
		return nil, time.Time{}, false, fmt.Errorf("library: check result of library %d: %w", categoryID, err)
	}
	return []byte(row.Result), time.Unix(row.CheckedAt, 0).UTC(), true, nil
}

// Save replaces a library's stored result.
func (c CheckResults) Save(ctx context.Context, categoryID int64, result []byte, at time.Time) error {
	return c.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).SaveLibraryCheck(ctx, librarydb.SaveLibraryCheckParams{CategoryID: categoryID, CheckedAt: at.Unix(), Result: string(result)})
	})
}
