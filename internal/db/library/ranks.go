package library

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// ProviderRank is a provider's place in one library's order, 1 first.
type ProviderRank struct {
	Provider   string
	CategoryID int64
	Rank       int64
}

// SetProviderRanks replaces the stored order, writing only when it differs; none leaves the newest value winning.
func SetProviderRanks(ctx context.Context, opened *store.Store, ranks []ProviderRank) error {
	want := make([]librarydb.ProviderRank, len(ranks))
	for at, one := range ranks {
		want[at] = librarydb.ProviderRank(one)
	}
	slices.SortFunc(want, func(a, b librarydb.ProviderRank) int {
		if a.Provider != b.Provider {
			return strings.Compare(a.Provider, b.Provider)
		}
		return int(a.CategoryID - b.CategoryID)
	})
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
		return nil
	})
	if err != nil {
		return fmt.Errorf("library: store provider ranks: %w", err)
	}
	return nil
}
