package library

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// changeChunk is how many marked works get their number in one write.
const changeChunk = 200

// ChangeLog reads what changed in a library, for paired instances.
type ChangeLog struct{ store *store.Store }

// NewChangeLog builds it over an open library.
func NewChangeLog(opened *store.Store) ChangeLog { return ChangeLog{store: opened} }

// Number gives every marked work its place in the log, and says how many there were.
func (c ChangeLog) Number(ctx context.Context) (int, error) {
	total := 0
	for {
		marked, err := librarydb.New(c.store.Read()).ListUnnumberedChanges(ctx, changeChunk)
		if err != nil || len(marked) == 0 {
			return total, wrapChange(err)
		}
		err = c.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
			queries := librarydb.New(tx)
			for _, workID := range marked {
				seq, err := queries.NextChangeSeq(ctx)
				if err != nil {
					return err
				}
				if err := queries.NumberChange(ctx, librarydb.NumberChangeParams{Seq: seq, WorkID: workID}); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return total, wrapChange(err)
		}
		total += len(marked)
		if len(marked) < changeChunk {
			return total, nil
		}
	}
}

func wrapChange(err error) error {
	if err != nil {
		return fmt.Errorf("library: number changes: %w", err)
	}
	return nil
}

// recordRemoval logs that a person took a work out of its libraries, which a paired instance may follow.
func recordRemoval(ctx context.Context, queries *librarydb.Queries, workID int64, at time.Time) error {
	if err := queries.SkipRemovedPeerWork(ctx, librarydb.SkipRemovedPeerWorkParams{At: at.Unix(), WorkID: sql.NullInt64{Int64: workID, Valid: true}}); err != nil {
		return err
	}
	if err := queries.DeclinePeerWork(ctx, librarydb.DeclinePeerWorkParams{At: sql.NullInt64{Int64: at.Unix(), Valid: true}, WorkID: sql.NullInt64{Int64: workID, Valid: true}}); err != nil {
		return err
	}
	libraries, err := queries.ListWorkLibraries(ctx, workID)
	if err != nil {
		return err
	}
	for _, category := range libraries {
		seq, err := queries.NextChangeSeq(ctx)
		if err != nil {
			return err
		}
		if err := queries.InsertWorkGoneByPerson(ctx, librarydb.InsertWorkGoneByPersonParams{
			Seq: seq, CategoryID: category, WorkID: workID, GoneAt: at.Unix(),
		}); err != nil {
			return err
		}
	}
	return nil
}
