package library

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// AbsentWork is a work of a collection a provider lists and the library lacks.
type AbsentWork struct{ Provider, ExternalID string }

// Key is the work as one string, "provider:id".
func (a AbsentWork) Key() string { return a.Provider + ":" + a.ExternalID }

// SetAbsent is the one count of a collection, for its list and its page: the works held plus those lacked. It answers that total.
func (f Franchises) SetAbsent(ctx context.Context, id int64, held int, absent []AbsentWork) (int64, error) {
	// The row with no ids says the collection was counted, also when nothing is lacked.
	wanted := append([]AbsentWork{{}}, absent...)
	slices.SortFunc(wanted, func(a, b AbsentWork) int {
		return cmp.Or(cmp.Compare(a.Provider, b.Provider), cmp.Compare(a.ExternalID, b.ExternalID))
	})
	wanted = slices.Compact(wanted)
	total := int64(held + len(wanted) - 1)
	stored, err := f.absentRows(ctx, []int64{id})
	if err != nil {
		return 0, err
	}
	row, err := librarydb.New(f.store.Read()).GetCollection(ctx, id)
	if err != nil {
		return 0, fmt.Errorf("library: collection %d: %w", id, err)
	}
	if slices.Equal(stored[id], wanted) && row.CompleteAt.Int64 == total {
		return total, nil
	}
	err = f.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		if err := queries.DeleteCollectionAbsent(ctx, id); err != nil {
			return err
		}
		for _, one := range wanted {
			if err := queries.AddCollectionAbsent(ctx, librarydb.AddCollectionAbsentParams{CollectionID: id, Provider: one.Provider, ExternalID: one.ExternalID}); err != nil {
				return err
			}
		}
		return queries.SetCollectionComplete(ctx, librarydb.SetCollectionCompleteParams{CompleteAt: sql.NullInt64{Int64: total, Valid: total > 0}, ID: id})
	})
	if err != nil {
		return 0, fmt.Errorf("library: count collection %d: %w", id, err)
	}
	return total, nil
}

// AbsentKeys answers, per collection, the keys of the works it was counted to lack.
func (f Franchises) AbsentKeys(ctx context.Context, ids []int64) (map[int64][]string, error) {
	rows, err := f.absentRows(ctx, ids)
	if err != nil {
		return nil, err
	}
	keys := make(map[int64][]string, len(rows))
	for id, works := range rows {
		for _, one := range works {
			if one != (AbsentWork{}) {
				keys[id] = append(keys[id], one.Key())
			}
		}
	}
	return keys, nil
}

func (f Franchises) absentRows(ctx context.Context, ids []int64) (map[int64][]AbsentWork, error) {
	list, err := json.Marshal(ids)
	if err != nil {
		return nil, fmt.Errorf("library: collection ids: %w", err)
	}
	rows, err := librarydb.New(f.store.Read()).ListCollectionAbsent(ctx, string(list))
	if err != nil {
		return nil, fmt.Errorf("library: lacked works of collections: %w", err)
	}
	out := map[int64][]AbsentWork{}
	for _, row := range rows {
		out[row.CollectionID] = append(out[row.CollectionID], AbsentWork{Provider: row.Provider, ExternalID: row.ExternalID})
	}
	return out, nil
}
