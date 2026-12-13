package jobs

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/jobsdb"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// itemRetryChunk bounds the rows one write touches (Invariant 2).
const itemRetryChunk = 200

// ItemRetries remembers which items of a sweep failed and when each may be tried again: a day after the first failure,
// a week after the second, a month after the rest. A sweep skips what is waiting, so a broken item costs one try per
// period instead of one per pass. Scope names the sweep; the delays are in queries/jobs/item_retry.sql.
type ItemRetries struct {
	store   *store.Store
	queries *jobsdb.Queries
}

// NewItemRetries builds the ledger over jobs.db.
func NewItemRetries(jobStore *store.Store) *ItemRetries {
	return &ItemRetries{store: jobStore, queries: jobsdb.New(jobStore.Read())}
}

// Waiting answers the items of the scope that may not be tried yet at now.
func (r *ItemRetries) Waiting(ctx context.Context, scope string, now time.Time) (map[string]struct{}, error) {
	items, err := r.queries.ListWaitingItems(ctx, jobsdb.ListWaitingItemsParams{Scope: scope, NextTryAt: now.Unix()})
	if err != nil {
		return nil, fmt.Errorf("jobs: list waiting items of %s: %w", scope, err)
	}
	waiting := make(map[string]struct{}, len(items))
	for _, item := range items {
		waiting[item] = struct{}{}
	}
	return waiting, nil
}

// Failed records one more failure for each item.
func (r *ItemRetries) Failed(ctx context.Context, scope string, items []string, now time.Time) error {
	for start := 0; start < len(items); start += itemRetryChunk {
		chunk := items[start:min(start+itemRetryChunk, len(items))]
		err := r.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
			queries := jobsdb.New(tx)
			for _, item := range chunk {
				if err := queries.RecordItemFailure(ctx, jobsdb.RecordItemFailureParams{Scope: scope, Item: item, Now: now.Unix()}); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return fmt.Errorf("jobs: record failures of %s: %w", scope, err)
		}
	}
	return nil
}

// Succeeded forgets the failures of items that now work.
func (r *ItemRetries) Succeeded(ctx context.Context, scope string, items []string) error {
	for start := 0; start < len(items); start += itemRetryChunk {
		chunk := items[start:min(start+itemRetryChunk, len(items))]
		err := r.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
			return jobsdb.New(tx).ClearItemFailures(ctx, jobsdb.ClearItemFailuresParams{Scope: scope, Items: chunk})
		})
		if err != nil {
			return fmt.Errorf("jobs: forget failures of %s: %w", scope, err)
		}
	}
	return nil
}

// Patience is the ledger bound to a clock and the item names a sweep uses, for a sweep that only needs "skip what failed
// lately"; a nil Patience skips nothing.
type Patience struct {
	retries *ItemRetries
	clock   clock.Clock
}

// NewPatience binds the ledger to a clock.
func NewPatience(retries *ItemRetries, clock clock.Clock) *Patience {
	return &Patience{retries: retries, clock: clock}
}

// Waiting answers the items of the scope that may not be tried yet.
func (p *Patience) Waiting(ctx context.Context, scope string) (map[string]struct{}, error) {
	if p == nil {
		return nil, nil
	}
	return p.retries.Waiting(ctx, scope, p.clock.Now())
}

// Failed records one more failure for each item.
func (p *Patience) Failed(ctx context.Context, scope string, items []string) error {
	if p == nil || len(items) == 0 {
		return nil
	}
	return p.retries.Failed(ctx, scope, items, p.clock.Now())
}

// Succeeded forgets the items' failures.
func (p *Patience) Succeeded(ctx context.Context, scope string, items []string) error {
	if p == nil || len(items) == 0 {
		return nil
	}
	return p.retries.Succeeded(ctx, scope, items)
}
