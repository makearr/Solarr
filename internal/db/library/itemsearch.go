package library

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// SearchOutcome is what one search of a wanted item came to.
type SearchOutcome string

// The results: no indexer answered, nothing was listed, every release was refused, or one was good.
const (
	SearchUnanswered SearchOutcome = "unanswered"
	SearchNothing    SearchOutcome = "nothing"
	SearchRefused    SearchOutcome = "refused"
	SearchFound      SearchOutcome = "found"
)

// SearchNote is the record of one search: Refusal is the rule that refused most releases.
type SearchNote struct {
	Result   SearchOutcome
	Refusal  string
	Releases int64
}

// searchesKept bounds one item's search history.
const searchesKept = 20

// NoteSearch records what a search of itemID came to, keeping the newest ones.
func (d Desired) NoteSearch(ctx context.Context, itemID, at int64, note SearchNote) error {
	err := d.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		if err := queries.InsertItemSearch(ctx, librarydb.InsertItemSearchParams{
			DesiredItemID: itemID, At: at, Result: string(note.Result), Refusal: note.Refusal, Releases: note.Releases,
		}); err != nil {
			return err
		}
		return queries.PruneItemSearches(ctx, librarydb.PruneItemSearchesParams{DesiredItemID: itemID, Keep: searchesKept})
	})
	if err != nil {
		return fmt.Errorf("library: note search of item %d: %w", itemID, err)
	}
	return nil
}

// Cause is why a wanted item is still missing, read from the last structured record of it.
type Cause string

// The causes, in the order they are decided: the first that holds wins.
const (
	CauseDownloading    Cause = "downloading"
	CauseNotReleased    Cause = "not_released"
	CauseWrongContent   Cause = "wrong_content"
	CauseBrokenAudio    Cause = "broken_audio"
	CauseProgramFiles   Cause = "program_files"
	CauseLossyAudio     Cause = "lossy_audio"
	CauseWaiting        Cause = "waiting"
	CauseDownloadFailed Cause = "download_failed"
	CauseSearchFailed   Cause = "search_failed"
	CauseNothingFound   Cause = "nothing_found"
	CauseRefused        Cause = "refused"
	CauseNotSearched    Cause = "not_searched"
)

// Causes is every cause, for validating a filter.
var Causes = []Cause{CauseDownloading, CauseNotReleased, CauseWrongContent, CauseBrokenAudio, CauseProgramFiles, CauseLossyAudio,
	CauseWaiting, CauseDownloadFailed, CauseSearchFailed, CauseNothingFound, CauseRefused, CauseNotSearched}

// blockedCause is the cause a blocklist entry b stands for, NULL for any other; detail_json may hold no JSON.
const blockedCause = `CASE CASE WHEN json_valid(b.detail_json) THEN json_extract(b.detail_json, '$.code') END
   WHEN 'identity_mismatch' THEN 'wrong_content' WHEN 'audio_gate' THEN 'broken_audio'
   WHEN 'payload_executable' THEN 'program_files' WHEN 'payload_not_lossless' THEN 'lossy_audio' END`

// causeJoins are what causeSQL reads beside desired_item di: its hunt_queue row and its newest search.
const causeJoins = ` LEFT JOIN hunt_queue h ON h.desired_item_id = di.id LEFT JOIN item_search_latest s ON s.desired_item_id = di.id`

// causeSQL names the cause of desired_item di; it takes the release cutoff, then now. The IN lists are built once a
// statement, so only the few items with a block are asked about theirs.
const causeSQL = `CASE
 WHEN di.id IN (SELECT a.desired_item_id FROM acquisition a WHERE a.state NOT IN ('IMPORTED', 'CLEANED', 'FAILED', 'CANCELLED')
   AND a.desired_item_id IS NOT NULL) THEN 'downloading'
 WHEN h.release_date > ? THEN 'not_released'
 ELSE COALESCE(CASE WHEN di.id IN (SELECT desired_item_id FROM blocklisted_release WHERE desired_item_id IS NOT NULL) THEN
     (SELECT ` + blockedCause + ` FROM blocklisted_release b
      WHERE b.desired_item_id = di.id AND b.created_at >= COALESCE(h.last_searched_at, 0) AND ` + blockedCause + ` IS NOT NULL
      ORDER BY b.created_at DESC, b.id DESC LIMIT 1) END,
   CASE WHEN h.postponed_until > ? THEN 'waiting' WHEN h.after_failure = 1 THEN 'download_failed'
   ELSE CASE s.result WHEN 'unanswered' THEN 'search_failed' WHEN 'nothing' THEN 'nothing_found'
     WHEN 'refused' THEN 'refused' WHEN 'found' THEN 'waiting' ELSE 'not_searched' END END)
 END`

// CauseClock is the moment causes are read at: an item released after ReleasedBefore is not out yet.
type CauseClock struct {
	Now, ReleasedBefore int64
}

// CauseCount is how many listed works have an item with this cause; Refusal splits the refused ones by rule.
type CauseCount struct {
	Cause   Cause
	Refusal string
	Works   int64
}

// wantedItems is the FROM and the conditions of a wanted, monitored item of a listed work, in the libraries asked for.
func wantedItems(categoryIDs []int64) (conditions string, arguments []any) {
	conditions = "di.monitored = 1 AND di.state IN ('MISSING', 'PARTIAL')"
	if categoryIDs != nil {
		fragment, ids, _ := membershipFragment("di.category_id IN (%s)", categoryIDs)
		conditions += " AND " + fragment
		arguments = append(arguments, ids...)
	}
	return conditions, arguments
}

// addCause keeps the works with a wanted item of the cause.
func addCause(predicates *store.Predicates, filter WorkFilter) {
	if filter.Cause == "" {
		return
	}
	conditions, arguments := wantedItems(filter.CategoryIDs)
	arguments = append(arguments, filter.CauseClock.ReleasedBefore, filter.CauseClock.Now, string(filter.Cause))
	predicates.Add("EXISTS (SELECT 1 FROM desired_item di"+causeJoins+
		" WHERE di.work_id = work.id AND "+conditions+" AND "+causeSQL+" = ?)", arguments...)
}

func composeCauses(filter WorkFilter) (string, []any) {
	// The rows are wanted items already, so of the wanted list's rule only the tracklist half is left to ask.
	filter.Cause, filter.WantedOnly = "", false
	categoryIDs := filter.CategoryIDs
	if categoryIDs != nil {
		// An item of an asked library makes its work visible, so the works are not asked again.
		filter.CategoryIDs, filter.RootFolderIDs = nil, nil
	}
	predicates := listPredicates(filter)
	conditions, itemArguments := wantedItems(categoryIDs)
	predicates.Add(conditions, itemArguments...)
	videoCategories, videoSubtypes, _ := filter.WantedVideos.encoded()
	predicates.Add(listedWhileWanted, videoSubtypes, videoCategories)
	arguments := []any{filter.CauseClock.ReleasedBefore, filter.CauseClock.Now}
	query := "SELECT cause, CASE WHEN cause = 'refused' THEN refusal ELSE '' END AS refusal, COUNT(DISTINCT work_id) FROM (" +
		"SELECT work.id AS work_id, " + causeSQL + " AS cause, COALESCE(s.refusal, '') AS refusal" +
		" FROM desired_item di CROSS JOIN work ON work.id = di.work_id" + workArtistJoin +
		causeJoins + predicates.Where() +
		" LIMIT -1) GROUP BY 1, 2 ORDER BY 3 DESC, 1, 2"
	return query, append(arguments, predicates.Args()...)
}

// WantedCauses counts the wanted works of a filter by cause. It visits the wanted items only, through their index.
func (w Works) WantedCauses(ctx context.Context, filter WorkFilter) ([]CauseCount, error) {
	query, arguments := composeCauses(filter)
	rows, err := w.store.Read().QueryContext(ctx, query, arguments...)
	if err != nil {
		return nil, fmt.Errorf("library: count wanted causes: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var counts []CauseCount
	for rows.Next() {
		var count CauseCount
		if err := rows.Scan(&count.Cause, &count.Refusal, &count.Works); err != nil {
			return nil, fmt.Errorf("library: scan wanted cause: %w", err)
		}
		count.Refusal = strings.TrimSpace(count.Refusal)
		counts = append(counts, count)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("library: count wanted causes: %w", err)
	}
	return counts, nil
}

// ExplainWantedCauses is SQLite's plan for the query WantedCauses runs.
func (w Works) ExplainWantedCauses(ctx context.Context, filter WorkFilter) (string, error) {
	query, arguments := composeCauses(filter)
	return w.store.ExplainQueryPlan(ctx, query, arguments...)
}

// NearMiss is a wanted item whose last search listed releases and refused them all.
type NearMiss struct {
	ItemID, WorkID, CategoryID int64
	// Group is the part group the item asks for, empty for a whole work.
	Group, Title, Artist string
	SearchedAt           int64
}

// NearMissCursor is the last near miss of a page; the zero value asks for the first.
type NearMissCursor struct{ At, ItemID int64 }

// NearMisses pages the near misses of a filter's wanted items, the latest searched first.
func (w Works) NearMisses(ctx context.Context, filter WorkFilter, before NearMissCursor, limit int) ([]NearMiss, error) {
	clock := filter.CauseClock
	filter.Cause, filter.WantedOnly = "", false
	categoryIDs := filter.CategoryIDs
	if categoryIDs != nil {
		filter.CategoryIDs, filter.RootFolderIDs = nil, nil
	}
	predicates := listPredicates(filter)
	conditions, itemArguments := wantedItems(categoryIDs)
	predicates.Add(conditions, itemArguments...)
	videoCategories, videoSubtypes, _ := filter.WantedVideos.encoded()
	predicates.Add(listedWhileWanted, videoSubtypes, videoCategories)
	predicates.Add(causeSQL+" = 'refused'", clock.ReleasedBefore, clock.Now)
	predicates.AddIf(before.ItemID != 0, "(s.at, di.id) < (?, ?)", before.At, before.ItemID)
	query := "SELECT di.id, work.id, di.category_id, di.media_ref, work.canonical_title, COALESCE(lead_person.shown_name, lead_person.name, ''), s.at" +
		" FROM desired_item di CROSS JOIN work ON work.id = di.work_id" + workArtistJoin + causeJoins + predicates.Where() +
		" ORDER BY s.at DESC, di.id DESC LIMIT ?"
	rows, err := w.store.Read().QueryContext(ctx, query, append(predicates.Args(), limit)...)
	if err != nil {
		return nil, fmt.Errorf("library: near misses: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var misses []NearMiss
	for rows.Next() {
		var miss NearMiss
		if err := rows.Scan(&miss.ItemID, &miss.WorkID, &miss.CategoryID, &miss.Group, &miss.Title, &miss.Artist, &miss.SearchedAt); err != nil {
			return nil, fmt.Errorf("library: scan near miss: %w", err)
		}
		misses = append(misses, miss)
	}
	return misses, rows.Err()
}
