// Package statistics reads and writes statistics.db: what was seen and done. Nothing that decides what to download,
// import, replace or delete reads it, so library.db is correct with it empty (revision 2, D7).
package statistics

import (
	"context"
	"database/sql"
	"fmt"
	"math"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/statisticsdb"
)

// HistoryEntry is what happened to one download, with what was known at the time.
type HistoryEntry struct {
	ID int64
	At int64
	// Kind is download.HistoryKind's value: download.grabbed, .imported, .failed or .removed.
	Kind                              string
	CategoryID, WorkID, AcquisitionID int64
	ReleaseTitle                      string
	// WorkTitle and LeadName name the work as it was then, so a row whose work is gone still says what it was.
	WorkTitle, LeadName     string
	Indexer, Client, Detail string
	// EventID is the jobs.db event a copied row came from; 0 for a row written here.
	EventID int64
}

// History is the download history, kept for good.
type History struct{ store *store.Store }

// NewHistory builds it over an open statistics store.
func NewHistory(opened *store.Store) History { return History{store: opened} }

// Append records one entry and answers its id.
func (h History) Append(ctx context.Context, entry HistoryEntry) (int64, error) {
	var id int64
	err := h.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		var err error
		id, err = statisticsdb.New(tx).AppendHistory(ctx, appendParams(entry))
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("statistics: append %s: %w", entry.Kind, err)
	}
	return id, nil
}

// Outcomes answers one page, newest first, of what became of downloads: imports and failures, without the grabs.
func (h History) Outcomes(ctx context.Context, beforeID int64, limit int) ([]HistoryEntry, error) {
	return h.list(ctx, 0, beforeID, limit, 1)
}

// List answers one page, newest first, of one work's history or of all with workID 0, cursored by id.
func (h History) List(ctx context.Context, workID, beforeID int64, limit int) ([]HistoryEntry, error) {
	return h.list(ctx, workID, beforeID, limit, 0)
}

func (h History) list(ctx context.Context, workID, beforeID int64, limit int, outcomes int64) ([]HistoryEntry, error) {
	if beforeID == 0 {
		beforeID = math.MaxInt64 // the newest page: a bound the id index can seek to
	}
	reader := statisticsdb.New(h.store.Read())
	var rows []statisticsdb.History
	var err error
	if workID == 0 {
		rows, err = reader.ListHistory(ctx, statisticsdb.ListHistoryParams{BeforeID: beforeID, Outcomes: outcomes, PageSize: int64(limit)})
	} else {
		rows, err = reader.ListHistoryOfWork(ctx, statisticsdb.ListHistoryOfWorkParams{WorkID: workID, BeforeID: beforeID, PageSize: int64(limit)})
	}
	if err != nil {
		return nil, fmt.Errorf("statistics: list history: %w", err)
	}
	entries := make([]HistoryEntry, len(rows))
	for i, row := range rows {
		entries[i] = HistoryEntry{
			ID: row.ID, At: row.At, Kind: row.Kind, CategoryID: row.CategoryID, WorkID: row.WorkID,
			AcquisitionID: row.AcquisitionID, ReleaseTitle: row.ReleaseTitle, WorkTitle: row.WorkTitle,
			LeadName: row.LeadName, Indexer: row.Indexer, Client: row.Client, Detail: row.Detail, EventID: row.EventID,
		}
	}
	return entries, nil
}

func appendParams(entry HistoryEntry) statisticsdb.AppendHistoryParams {
	return statisticsdb.AppendHistoryParams{
		At: entry.At, Kind: entry.Kind, CategoryID: entry.CategoryID, WorkID: entry.WorkID, AcquisitionID: entry.AcquisitionID,
		ReleaseTitle: entry.ReleaseTitle, WorkTitle: entry.WorkTitle, LeadName: entry.LeadName, Indexer: entry.Indexer,
		Client: entry.Client, Detail: entry.Detail, EventID: entry.EventID,
	}
}

// MoveWork gives one work's history to another, for a work merged into it.
func (h History) MoveWork(ctx context.Context, fromWorkID, toWorkID int64) error {
	err := h.store.Write(ctx, store.PrioNormal, func(ctx context.Context, tx *sql.Tx) error {
		return statisticsdb.New(tx).MoveHistoryToWork(ctx, statisticsdb.MoveHistoryToWorkParams{ToWorkID: toWorkID, FromWorkID: fromWorkID})
	})
	if err != nil {
		return fmt.Errorf("statistics: move history of work %d to %d: %w", fromWorkID, toWorkID, err)
	}
	return nil
}
