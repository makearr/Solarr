package library

import (
	"context"
	"fmt"

	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// UpgradeHistory is when an item's work last got a file (0 never) and how often the item was imported since a time.
func (d Desired) UpgradeHistory(ctx context.Context, desiredItemID, since int64) (arrivedAt, imports int64, err error) {
	row, err := librarydb.New(d.store.Read()).UpgradeHistoryForItem(ctx, librarydb.UpgradeHistoryForItemParams{ItemID: desiredItemID, ImportsSince: since})
	if err != nil {
		return 0, 0, fmt.Errorf("library: upgrade history of item %d: %w", desiredItemID, err)
	}
	return row.ArrivedAt, row.RecentImports, nil
}
