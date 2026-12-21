package library

import (
	"context"
	"database/sql"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

var BuildMatchQueryForTest = buildMatchQuery

type WorkPartsForTest struct{ listed workParts }

func (w *WorkPartsForTest) Of(ctx context.Context, queries *librarydb.Queries, workID int64) ([]librarydb.WorkPart, error) {
	return w.listed.of(ctx, queries, workID)
}

// Attributes writes media_attributes rows for the external tests.
type Attributes struct{ store *store.Store }

// NewAttributes builds it over an open library store.
func NewAttributes(opened *store.Store) Attributes { return Attributes{store: opened} }

// Intern finds or creates the media_attributes row for claim.
func (a Attributes) Intern(ctx context.Context, claim AttributeClaim) (int64, error) {
	var id int64
	err := a.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		row, err := librarydb.New(tx).InternAttributes(ctx, internParams(claim))
		if err != nil {
			return err
		}
		id = row.ID
		return nil
	})
	return id, err
}
