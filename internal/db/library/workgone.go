package library

import (
	"context"
	"database/sql"
	"errors"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// workGone says a write that failed was aimed at a work removed meanwhile (a revert under a running enrich or expansion).
func workGone(ctx context.Context, opened *store.Store, workID int64) bool {
	_, err := librarydb.New(opened.Read()).GetWork(ctx, workID)
	return errors.Is(err, sql.ErrNoRows)
}

// WorkRemoved says no work has the id any more; a read that failed says nothing and is false.
func WorkRemoved(ctx context.Context, opened *store.Store, workID int64) bool {
	return workGone(ctx, opened, workID)
}
