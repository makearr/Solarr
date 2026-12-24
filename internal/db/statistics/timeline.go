package statistics

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/statisticsdb"
)

// Timeline reads the statistics' sources of a work's timeline: the judged releases and the download history.
type Timeline struct{ store *store.Store }

// NewTimeline builds it over an open statistics store.
func NewTimeline(opened *store.Store) Timeline { return Timeline{store: opened} }

// Events answers up to limit events of each source below the cursor; history of a library the caller may not see is
// left out, and one of no library is read only when unplaced says so.
func (t Timeline) Events(ctx context.Context, workID int64, items map[int64]int64, visible func(categoryID int64) bool,
	cursor library.TimelineCursor, limit int,
) ([]library.TimelineEvent, error) {
	queries := statisticsdb.New(t.store.Read())
	var events []library.TimelineEvent

	at, id := cursor.Before(library.TimelineRelease)
	decisions, err := queries.ListTimelineDecisions(ctx, statisticsdb.ListTimelineDecisionsParams{
		Items: library.ItemList(items), BeforeAt: at, BeforeID: id, PageSize: int64(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("statistics: timeline decisions: %w", err)
	}
	for _, row := range decisions {
		reasons := row.RejectionsJson
		if row.Outcome == "DEFER" {
			reasons = row.DeferralsJson
		}
		events = append(events, library.TimelineEvent{
			Kind: library.TimelineRelease, ID: row.ID, At: row.DecidedAt, ItemID: row.DesiredItemID, CategoryID: items[row.DesiredItemID],
			Code: row.Outcome, Detail: rulesOf(reasons), Title: row.Title,
		})
	}

	at, id = cursor.Before(library.TimelineHistory)
	history, err := queries.ListTimelineHistory(ctx, statisticsdb.ListTimelineHistoryParams{
		WorkID: workID, BeforeAt: at, BeforeID: id, PageSize: int64(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("statistics: timeline history: %w", err)
	}
	for _, row := range history {
		if !visible(row.CategoryID) {
			continue
		}
		events = append(events, library.TimelineEvent{
			Kind: library.TimelineHistory, ID: row.ID, At: row.At, CategoryID: row.CategoryID,
			Code: strings.TrimPrefix(strings.TrimPrefix(row.Kind, "download."), "file."), Detail: row.Detail,
			Title: row.ReleaseTitle, Indexer: row.Indexer,
		})
	}
	return events, nil
}

// rulesOf joins the distinct rules of a decision's rejections, or reasons of its deferrals.
func rulesOf(reasons sql.NullString) string {
	var read []struct{ Rule, Reason string }
	if json.Unmarshal([]byte(reasons.String), &read) != nil {
		return ""
	}
	var rules []string
	for _, reason := range read {
		if rule := cmp.Or(reason.Rule, reason.Reason); !slices.Contains(rules, rule) {
			rules = append(rules, rule)
		}
	}
	return strings.Join(rules, ",")
}
