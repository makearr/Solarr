package jobs

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/jobsdb"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// Dismissals remembers which health warnings were dismissed, in jobs.db so a restart keeps them.
type Dismissals struct {
	store *store.Store
	clock clock.Clock
}

// NewDismissals builds the dismissals over jobStore.
func NewDismissals(jobStore *store.Store, cl clock.Clock) Dismissals {
	return Dismissals{store: jobStore, clock: cl}
}

// Dismissed lists the dismissed check ids.
func (d Dismissals) Dismissed(ctx context.Context) ([]string, error) {
	ids, err := jobsdb.New(d.store.Read()).ListHealthDismissals(ctx)
	if err != nil {
		return nil, fmt.Errorf("jobs: list dismissed warnings: %w", err)
	}
	return ids, nil
}

// Dismiss hides a warning until it has gone and come again.
func (d Dismissals) Dismiss(ctx context.Context, checkID string) error {
	err := d.store.Write(ctx, store.PrioNormal, func(ctx context.Context, tx *sql.Tx) error {
		return jobsdb.New(tx).DismissHealthCheck(ctx, jobsdb.DismissHealthCheckParams{CheckID: checkID, DismissedAt: d.clock.Now().Unix()})
	})
	if err != nil {
		return fmt.Errorf("jobs: dismiss warning %s: %w", checkID, err)
	}
	return nil
}

// Restore shows the warnings again.
func (d Dismissals) Restore(ctx context.Context, checkIDs ...string) error {
	if len(checkIDs) == 0 {
		return nil
	}
	err := d.store.Write(ctx, store.PrioNormal, func(ctx context.Context, tx *sql.Tx) error {
		for _, id := range checkIDs {
			if err := jobsdb.New(tx).RestoreHealthCheck(ctx, id); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("jobs: restore warnings: %w", err)
	}
	return nil
}
