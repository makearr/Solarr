package statistics

import (
	"context"
	"fmt"
	"time"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/statisticsdb"
)

// Activity is what happened in one span: searches made and the downloads grabbed, imported and failed.
type Activity struct {
	Searches, Grabbed, Imported, Failed int64
}

// ActivityBetween counts the span [from, until) from the search log and the download history.
func ActivityBetween(ctx context.Context, opened *store.Store, from, until time.Time) (Activity, error) {
	queries := statisticsdb.New(opened.Read())
	searches, err := queries.CountSearchesBetween(ctx, statisticsdb.CountSearchesBetweenParams{FromAt: from.Unix(), UntilAt: until.Unix()})
	if err != nil {
		return Activity{}, fmt.Errorf("statistics: count searches: %w", err)
	}
	rows, err := queries.CountHistoryByKindBetween(ctx, statisticsdb.CountHistoryByKindBetweenParams{FromAt: from.Unix(), UntilAt: until.Unix()})
	if err != nil {
		return Activity{}, fmt.Errorf("statistics: count history: %w", err)
	}
	activity := Activity{Searches: searches}
	for _, row := range rows {
		switch row.Kind {
		case "download.grabbed":
			activity.Grabbed = row.Events
		case "download.imported":
			activity.Imported = row.Events
		case "download.failed":
			activity.Failed = row.Events
		}
	}
	return activity, nil
}
