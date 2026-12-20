package library

import (
	"context"
	"fmt"

	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// OriginalLanguage is the language the work of an item was made in ("ja"), empty when it is not known.
func (d Desired) OriginalLanguage(ctx context.Context, itemID int64) (string, error) {
	queries := librarydb.New(d.store.Read())
	item, err := queries.GetDesiredItem(ctx, itemID)
	if err != nil {
		return "", fmt.Errorf("library: item %d: %w", itemID, err)
	}
	work, err := queries.GetWork(ctx, item.WorkID)
	if err != nil {
		return "", fmt.Errorf("library: original language of work %d: %w", item.WorkID, err)
	}
	return work.OriginalLanguage.String, nil
}
