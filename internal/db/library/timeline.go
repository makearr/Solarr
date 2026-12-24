package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// TimelineKind is the source an event of an item's timeline was read from. The order breaks ties within one second.
type TimelineKind int

// The kinds, in the order events of one moment are listed.
const (
	TimelineHistory TimelineKind = iota
	TimelineImportCheck
	TimelineBlocked
	TimelineDownload
	TimelineRelease
	TimelineSearch
	TimelineRequest
	TimelineAdded
)

// TimelineEvent is one thing that happened to a wanted work. Code and Detail are structured codes, never sentences,
// except a download's and a history entry's own message.
type TimelineEvent struct {
	Kind                         TimelineKind
	ID, At, ItemID, CategoryID   int64
	Code, Detail, Title, Indexer string
	Releases                     int64
}

// TimelineCursor is the last event a page showed: the next page holds what sorts after it, newest first.
type TimelineCursor struct {
	At   int64
	Kind TimelineKind
	ID   int64
}

// Before is the bound one source reads below: events at an earlier time, or at this time with a smaller id.
func (c TimelineCursor) Before(kind TimelineKind) (at, id int64) {
	switch {
	case kind < c.Kind:
		return c.At, 0
	case kind == c.Kind:
		return c.At, c.ID
	default:
		return c.At, maxTimelineID
	}
}

const maxTimelineID = int64(1<<63 - 1)

// StartOfTimeline is the cursor of the first page.
var StartOfTimeline = TimelineCursor{At: maxTimelineID, Kind: -1}

// MergeTimeline orders events newest first and keeps the first limit of them.
func MergeTimeline(events []TimelineEvent, limit int) []TimelineEvent {
	slices.SortFunc(events, func(a, b TimelineEvent) int {
		switch {
		case a.At != b.At:
			return compareNewest(a.At, b.At)
		case a.Kind != b.Kind:
			return int(a.Kind - b.Kind)
		default:
			return compareNewest(a.ID, b.ID)
		}
	})
	return events[:min(len(events), limit)]
}

func compareNewest(a, b int64) int {
	switch {
	case a > b:
		return -1
	case a < b:
		return 1
	}
	return 0
}

// Timeline reads the library's sources of a work's timeline.
type Timeline struct {
	desired Desired
}

// NewTimeline builds it over an open library store.
func NewTimeline(d Desired) Timeline { return Timeline{desired: d} }

// Items are the work's wanted items, each with its library.
func (t Timeline) Items(ctx context.Context, workID int64) (map[int64]int64, error) {
	rows, err := librarydb.New(t.desired.store.Read()).ListTimelineItems(ctx, workID)
	if err != nil {
		return nil, fmt.Errorf("library: timeline items of work %d: %w", workID, err)
	}
	items := make(map[int64]int64, len(rows))
	for _, row := range rows {
		items[row.ID] = row.CategoryID
	}
	return items, nil
}

// ItemList writes item ids as the JSON array the timeline queries read.
func ItemList(items map[int64]int64) string {
	ids := make([]string, 0, len(items))
	for id := range items {
		ids = append(ids, strconv.FormatInt(id, 10))
	}
	slices.Sort(ids)
	return "[" + strings.Join(ids, ",") + "]"
}

// Events answers up to limit events of each library source below the cursor. items maps each item the caller may see
// to its library; visible says whether the caller may see a request of a library.
func (t Timeline) Events(ctx context.Context, workID int64, items map[int64]int64, visible func(categoryID int64) bool,
	cursor TimelineCursor, limit int,
) ([]TimelineEvent, error) {
	queries := librarydb.New(t.desired.store.Read())
	list, page := ItemList(items), int64(limit)
	var events []TimelineEvent
	add := func(event TimelineEvent, itemID sql.NullInt64) {
		event.ItemID = itemID.Int64
		event.CategoryID = items[itemID.Int64]
		events = append(events, event)
	}

	at, id := cursor.Before(TimelineSearch)
	searches, err := queries.ListTimelineSearches(ctx, librarydb.ListTimelineSearchesParams{Items: list, BeforeAt: at, BeforeID: id, PageSize: page})
	if err != nil {
		return nil, fmt.Errorf("library: timeline searches: %w", err)
	}
	for _, row := range searches {
		add(TimelineEvent{Kind: TimelineSearch, ID: row.ID, At: row.At, Code: row.Result, Detail: row.Refusal, Releases: row.Releases},
			sql.NullInt64{Int64: row.DesiredItemID, Valid: true})
	}

	at, id = cursor.Before(TimelineImportCheck)
	checks, err := queries.ListTimelineImportChecks(ctx, librarydb.ListTimelineImportChecksParams{Items: list, BeforeAt: at, BeforeID: id, PageSize: page})
	if err != nil {
		return nil, fmt.Errorf("library: timeline import checks: %w", err)
	}
	for _, row := range checks {
		add(TimelineEvent{Kind: TimelineImportCheck, ID: row.ID, At: row.DecidedAt, Code: row.Outcome, Detail: codeOf(row.ReasonJson)},
			sql.NullInt64{Int64: row.DesiredItemID, Valid: true})
	}

	at, id = cursor.Before(TimelineBlocked)
	blocks, err := queries.ListTimelineBlocks(ctx, librarydb.ListTimelineBlocksParams{Items: list, BeforeAt: at, BeforeID: id, PageSize: page})
	if err != nil {
		return nil, fmt.Errorf("library: timeline blocked releases: %w", err)
	}
	for _, row := range blocks {
		add(TimelineEvent{Kind: TimelineBlocked, ID: row.ID, At: row.CreatedAt, Code: row.Reason, Detail: codeOf(row.DetailJson.String), Title: row.Title},
			row.DesiredItemID)
	}

	at, id = cursor.Before(TimelineDownload)
	downloads, err := queries.ListTimelineDownloads(ctx, librarydb.ListTimelineDownloadsParams{Items: list, BeforeAt: at, BeforeID: id, PageSize: page})
	if err != nil {
		return nil, fmt.Errorf("library: timeline downloads: %w", err)
	}
	for _, row := range downloads {
		add(TimelineEvent{Kind: TimelineDownload, ID: row.ID, At: row.UpdatedAt, Code: row.State, Detail: row.LastError.String, Title: row.CandidateTitle.String},
			row.DesiredItemID)
	}

	at, id = cursor.Before(TimelineRequest)
	requests, err := queries.ListTimelineRequests(ctx, librarydb.ListTimelineRequestsParams{
		WorkID: sql.NullInt64{Int64: workID, Valid: true}, BeforeAt: at, BeforeID: id, PageSize: page,
	})
	if err != nil {
		return nil, fmt.Errorf("library: timeline requests: %w", err)
	}
	for _, row := range requests {
		if visible(row.CategoryID.Int64) {
			events = append(events, TimelineEvent{Kind: TimelineRequest, ID: row.ID, At: row.CreatedAt, CategoryID: row.CategoryID.Int64, Code: row.State})
		}
	}

	added, err := queries.GetTimelineAdded(ctx, workID)
	if errors.Is(err, sql.ErrNoRows) {
		return events, nil
	}
	if err != nil {
		return nil, fmt.Errorf("library: when work %d was added: %w", workID, err)
	}
	if at, id = cursor.Before(TimelineAdded); added < at || (added == at && 1 < id) {
		events = append(events, TimelineEvent{Kind: TimelineAdded, ID: 1, At: added})
	}
	return events, nil
}

// codeOf reads the code of a structured record; "" for one without.
func codeOf(record string) string {
	var read struct {
		Code string `json:"code"`
	}
	if json.Unmarshal([]byte(record), &read) != nil {
		return ""
	}
	return read.Code
}
