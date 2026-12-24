package acquire

import (
	"context"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/statistics"
)

// History satisfies apiserver.History over the download history in statistics.db.
type History struct {
	History statistics.History
}

func (a History) List(ctx context.Context, workID, beforeID int64, limit int) ([]apiserver.HistoryRow, error) {
	entries, err := a.History.List(ctx, workID, beforeID, limit)
	if err != nil {
		return nil, err
	}
	return historyRows(entries), nil
}

// Outcomes leaves the grabs out.
func (a History) Outcomes(ctx context.Context, beforeID int64, limit int) ([]apiserver.HistoryRow, error) {
	entries, err := a.History.Outcomes(ctx, beforeID, limit)
	if err != nil {
		return nil, err
	}
	return historyRows(entries), nil
}

func historyRows(entries []statistics.HistoryEntry) []apiserver.HistoryRow {
	rows := make([]apiserver.HistoryRow, len(entries))
	for i, entry := range entries {
		row := apiserver.HistoryRow{
			ID: entry.ID, At: time.Unix(entry.At, 0).UTC(), Kind: strings.TrimPrefix(strings.TrimPrefix(entry.Kind, "download."), "file."),
			CategoryID: entry.CategoryID, WorkTitle: entry.WorkTitle, Artist: entry.LeadName, ReleaseTitle: entry.ReleaseTitle,
			Indexer: entry.Indexer, Client: entry.Client, Detail: entry.Detail,
		}
		if entry.WorkID != 0 {
			workID := entry.WorkID
			row.WorkID = &workID
		}
		rows[i] = row
	}
	return rows
}
