package statistics

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"time"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/statisticsdb"
)

// indexerUseMetric counts each indexer's search requests a day; value is the results, count the requests.
const indexerUseMetric = "indexer.queries"

// IndexerUseDays is how many days of requests are kept and summed.
const IndexerUseDays = 30

// IndexerUse is what one indexer was asked and answered.
type IndexerUse struct{ Queries, Results int64 }

func dayOf(at time.Time) int64 { return at.Unix() / int64(24*time.Hour/time.Second) }

// AddIndexerUse adds one search's requests and results to the indexer's day, and drops days past the window.
func (r Rollup) AddIndexerUse(ctx context.Context, indexerID int64, use IndexerUse, at time.Time) error {
	err := r.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := statisticsdb.New(tx)
		if err := queries.DeleteStatRollupBefore(ctx, statisticsdb.DeleteStatRollupBeforeParams{Metric: indexerUseMetric, Before: dayOf(at) - IndexerUseDays + 1}); err != nil {
			return err
		}
		return queries.AddStatRollup(ctx, statisticsdb.AddStatRollupParams{
			Metric: indexerUseMetric, Dimension: strconv.FormatInt(indexerID, 10), Period: dayOf(at),
			Value: float64(use.Results), Count: use.Queries, ComputedAt: at.Unix(),
		})
	})
	if err != nil {
		return fmt.Errorf("statistics: add indexer use: %w", err)
	}
	return nil
}

// IndexerUsage sums the last IndexerUseDays days, by indexer id.
func (r Rollup) IndexerUsage(ctx context.Context, now time.Time) (map[int64]IndexerUse, error) {
	rows, err := statisticsdb.New(r.store.Read()).SumStatRollupSince(ctx, statisticsdb.SumStatRollupSinceParams{Metric: indexerUseMetric, Since: dayOf(now) - IndexerUseDays + 1})
	if err != nil {
		return nil, fmt.Errorf("statistics: indexer usage: %w", err)
	}
	use := make(map[int64]IndexerUse, len(rows))
	for _, row := range rows {
		if id, err := strconv.ParseInt(row.Dimension, 10, 64); err == nil {
			use[id] = IndexerUse{Queries: row.Count, Results: int64(row.Value)}
		}
	}
	return use, nil
}
