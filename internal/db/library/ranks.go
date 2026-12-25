package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/metadata/metaresolve"
)

// placeChunk is how many works one write of the pass places again.
const placeChunk = 200

// notAnswers are providers whose values Solarr worked out itself; writing one is no provider's fresh answer.
var notAnswers = []string{"merge", "detected", metaresolve.ManualProvider}

// ProviderRank is a provider's place in one library's order, 1 first.
type ProviderRank struct {
	Provider   string
	CategoryID int64
	Rank       int64
}

// writeWorkFields is the one way a work's values are written: it stores the rows and gives each its place in the order.
func writeWorkFields(ctx context.Context, queries *librarydb.Queries, workID int64, rows ...librarydb.SetWorkFieldParams) error {
	for _, row := range rows {
		if err := queries.SetWorkField(ctx, row); err != nil {
			return fmt.Errorf("library: set field %s: %w", row.Field, err)
		}
	}
	return placeWorks(ctx, queries, []int64{workID})
}

// forgetDelivered takes the place from everything the answering providers held before their answer is written, so that a
// value the answer no longer holds cannot beat a newer one. Aliases are written apart and keep theirs.
func forgetDelivered(ctx context.Context, queries *librarydb.Queries, workID int64, rows []librarydb.SetWorkFieldParams) error {
	var seen []string
	for _, row := range rows {
		if slices.Contains(seen, row.Provider) || slices.Contains(notAnswers, row.Provider) {
			continue
		}
		seen = append(seen, row.Provider)
		if err := queries.ForgetDelivered(ctx, librarydb.ForgetDeliveredParams{WorkID: workID, Provider: row.Provider, KeptField: WorkFieldAliases}); err != nil {
			return fmt.Errorf("library: forget what %s delivered: %w", row.Provider, err)
		}
	}
	return nil
}

func placeWorks(ctx context.Context, queries *librarydb.Queries, workIDs []int64) error {
	raw, err := jsonList(workIDs)
	if err != nil {
		return err
	}
	if err := queries.PlaceWorkFields(ctx, raw); err != nil {
		return fmt.Errorf("library: place values: %w", err)
	}
	return nil
}

func sortedRanks(ranks []ProviderRank) []librarydb.ProviderRank {
	rows := make([]librarydb.ProviderRank, len(ranks))
	for at, one := range ranks {
		rows[at] = librarydb.ProviderRank(one)
	}
	slices.SortFunc(rows, func(a, b librarydb.ProviderRank) int {
		if a.Provider != b.Provider {
			return strings.Compare(a.Provider, b.Provider)
		}
		return int(a.CategoryID - b.CategoryID)
	})
	return rows
}

// ProviderOrderDue says the stored order differs from ranks, or a pass over the values has not finished.
func ProviderOrderDue(ctx context.Context, opened *store.Store, ranks []ProviderRank) (bool, error) {
	queries := librarydb.New(opened.Read())
	have, err := queries.ListProviderRanks(ctx)
	if err != nil {
		return false, fmt.Errorf("library: provider ranks: %w", err)
	}
	if !slices.Equal(have, sortedRanks(ranks)) {
		return true, nil
	}
	_, err = queries.GetProviderRankPass(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// SetProviderRanks replaces the stored order where it differs and notes that every value has to be placed again.
func SetProviderRanks(ctx context.Context, opened *store.Store, ranks []ProviderRank) error {
	want := sortedRanks(ranks)
	have, err := librarydb.New(opened.Read()).ListProviderRanks(ctx)
	if err != nil {
		return fmt.Errorf("library: provider ranks: %w", err)
	}
	if slices.Equal(have, want) {
		return nil
	}
	err = opened.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		if err := queries.DeleteProviderRanks(ctx); err != nil {
			return err
		}
		for _, one := range want {
			if err := queries.AddProviderRank(ctx, librarydb.AddProviderRankParams(one)); err != nil {
				return err
			}
		}
		return queries.StartProviderRankPass(ctx)
	})
	if err != nil {
		return fmt.Errorf("library: store provider ranks: %w", err)
	}
	return nil
}

// PlaceValues finishes a pass, a chunk of works per write; stopped half way it goes on from there next time.
func PlaceValues(ctx context.Context, opened *store.Store) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		after, err := librarydb.New(opened.Read()).GetProviderRankPass(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("library: placing values: %w", err)
		}
		ids, err := librarydb.New(opened.Read()).ListPlacedWorks(ctx, librarydb.ListPlacedWorksParams{After: after, Page: placeChunk})
		if err != nil {
			return fmt.Errorf("library: placing values: %w", err)
		}
		err = opened.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
			queries := librarydb.New(tx)
			// A pass started again meanwhile has moved the mark back, and this chunk must not skip its beginning.
			now, err := queries.GetProviderRankPass(ctx)
			if err != nil || now != after {
				return err
			}
			if len(ids) == 0 {
				return queries.EndProviderRankPass(ctx)
			}
			if err := placeWorks(ctx, queries, ids); err != nil {
				return err
			}
			return queries.MoveProviderRankPass(ctx, ids[len(ids)-1])
		})
		if err != nil {
			return fmt.Errorf("library: placing values: %w", err)
		}
	}
}
