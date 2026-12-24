package acquire

import (
	"context"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/statistics"
)

// Timeline satisfies apiserver.Timeline: the library's and the statistics' records of a work's items, merged.
type Timeline struct {
	Library    library.Timeline
	Statistics statistics.Timeline
}

// kinds names each source of the timeline as the API does, in the order of library.TimelineKind.
var kinds = []string{"history", "import_check", "blocked", "download", "release", "search", "request", "added"}

// Events is one page of what happened to a work, newest first, below the cursor.
func (a Timeline) Events(ctx context.Context, workID int64, visible func(categoryID int64) bool,
	after apiserver.TimelineCursor, limit int,
) ([]apiserver.TimelineRow, error) {
	cursor := library.StartOfTimeline
	if after.At != 0 {
		cursor = library.TimelineCursor{At: after.At, Kind: library.TimelineKind(after.Kind), ID: after.ID}
	}
	all, err := a.Library.Items(ctx, workID)
	if err != nil {
		return nil, err
	}
	items := make(map[int64]int64, len(all))
	for item, category := range all {
		if visible(category) {
			items[item] = category
		}
	}
	events, err := a.Library.Events(ctx, workID, items, visible, cursor, limit)
	if err != nil {
		return nil, err
	}
	more, err := a.Statistics.Events(ctx, workID, items, visible, cursor, limit)
	if err != nil {
		return nil, err
	}
	merged := library.MergeTimeline(append(events, more...), limit)
	rows := make([]apiserver.TimelineRow, len(merged))
	for i, event := range merged {
		rows[i] = apiserver.TimelineRow{
			At: event.At, ID: event.ID, Releases: event.Releases, KindIndex: int(event.Kind), Kind: kinds[event.Kind],
			Code: event.Code, Detail: event.Detail, Title: event.Title, Index: event.Indexer,
		}
	}
	return rows, nil
}
