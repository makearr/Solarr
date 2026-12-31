package library_test

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
)

const causesNow = 10_000

// wantedByCause is one wanted album per cause, work and item ids the same, all in library 3; work 20 is in library 4.
func wantedByCause(t *testing.T) *store.Store {
	t.Helper()
	opened, _ := newLibrary(t)
	exec := func(statement string, arguments ...any) {
		t.Helper()
		err := opened.Write(t.Context(), store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, statement, arguments...)
			return err
		})
		if err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	album := func(id, categoryID int) {
		t.Helper()
		exec("INSERT INTO work (id, media_type, canonical_title, sort_title, added_at, updated_at) VALUES (?, 'music', ?, ?, 1, 1)", id, fmt.Sprint("Album ", id), fmt.Sprint("album ", id))
		exec("INSERT INTO work_part (work_id, media_ref) VALUES (?, 'one')", id)
		exec("INSERT INTO desired_item (id, work_id, category_id, profile_id, state) VALUES (?, ?, ?, 1, 'MISSING')", id, id, categoryID)
		exec("INSERT INTO hunt_queue (desired_item_id, class, priority, last_searched_at) VALUES (?, 'missing', 0, 500)", id)
	}
	for id := 1; id <= 10; id++ {
		album(id, 3)
	}
	album(20, 4)
	for id := 11; id <= 14; id++ {
		album(id, 3)
	}
	block := func(item int, detail string, at int) {
		t.Helper()
		exec("INSERT INTO blocklisted_release (guid, title, desired_item_id, reason, detail_json, source, created_at) VALUES (?, 't', ?, 'CORRUPT', ?, 'auto', ?)",
			fmt.Sprint("b", item, at), item, detail, at)
	}
	block(11, `{"code":"audio_gate"}`, 600)
	block(12, `{"code":"payload_executable","file":"a.exe"}`, 600)
	// The newest named block wins; a later one that names nothing does not hide it.
	block(13, `{"code":"audio_gate"}`, 600)
	block(13, `{"code":"payload_not_lossless","file":"a.mp3"}`, 700)
	block(13, "not JSON", 800)
	block(14, "not JSON", 600)
	// An album with no tracklist yet waits for metadata and is not counted.
	album(15, 3)
	exec("DELETE FROM work_part WHERE work_id = 15")
	exec("INSERT INTO acquisition (desired_item_id, downloader_id, download_client_ref, protocol, state, created_at, updated_at) VALUES (1, 1, 'a', 'usenet', 'DOWNLOADING', 1, 1)")
	exec("UPDATE hunt_queue SET release_date = ? WHERE desired_item_id = 2", causesNow+1)
	exec("INSERT INTO blocklisted_release (guid, title, desired_item_id, reason, detail_json, source, created_at) VALUES ('g', 't', 3, 'IMPORT_FAILED', '{\"code\":\"identity_mismatch\"}', 'auto', 600)")
	exec("UPDATE hunt_queue SET postponed_until = ? WHERE desired_item_id = 4", causesNow+1)
	exec("UPDATE hunt_queue SET after_failure = 1 WHERE desired_item_id = 5")
	// A mismatch older than the last search is history, and another library's item does not count.
	exec("INSERT INTO blocklisted_release (guid, title, desired_item_id, reason, detail_json, source, created_at) VALUES ('h', 't', 10, 'IMPORT_FAILED', '{\"code\":\"identity_mismatch\"}', 'auto', 400)")
	exec("INSERT INTO desired_item (id, work_id, category_id, profile_id, state, media_sort_key) VALUES (30, 10, 4, 1, 'MISSING', 'b')")
	exec("INSERT INTO hunt_queue (desired_item_id, class, priority, after_failure) VALUES (30, 'missing', 0, 1)")
	desired := library.NewDesired(opened)
	for item, note := range map[int64]library.SearchNote{
		6: {Result: library.SearchUnanswered}, 7: {Result: library.SearchNothing},
		8: {Result: library.SearchRefused, Refusal: "quality", Releases: 4}, 9: {Result: library.SearchFound, Releases: 1},
		20: {Result: library.SearchRefused, Refusal: "size", Releases: 2},
	} {
		// An older search says nothing once a newer one is noted.
		if err := desired.NoteSearch(t.Context(), item, 100, library.SearchNote{Result: library.SearchNothing}); err != nil {
			t.Fatal(err)
		}
		if err := desired.NoteSearch(t.Context(), item, 500, note); err != nil {
			t.Fatal(err)
		}
	}
	// A search noted late but run earlier does not replace the newest one.
	if err := desired.NoteSearch(t.Context(), 7, 50, library.SearchNote{Result: library.SearchRefused, Refusal: "late"}); err != nil {
		t.Fatal(err)
	}
	return opened
}

func causeFilter(categoryIDs []int64) library.WorkFilter {
	return library.WorkFilter{CategoryIDs: categoryIDs, WantedOnly: true, CauseClock: library.CauseClock{Now: causesNow, ReleasedBefore: causesNow}}
}

func TestWantedCauses_EachItemFallsUnderTheFirstCauseThatHolds(t *testing.T) {
	works := library.NewWorks(wantedByCause(t))
	counts, err := works.WantedCauses(t.Context(), causeFilter([]int64{3}))
	if err != nil {
		t.Fatal(err)
	}
	want := []library.CauseCount{
		{Cause: library.CauseNotSearched, Works: 2}, {Cause: library.CauseWaiting, Works: 2},
		{Cause: library.CauseBrokenAudio, Works: 1},
		{Cause: library.CauseDownloadFailed, Works: 1}, {Cause: library.CauseDownloading, Works: 1}, {Cause: library.CauseLossyAudio, Works: 1},
		{Cause: library.CauseNotReleased, Works: 1},
		{Cause: library.CauseNothingFound, Works: 1}, {Cause: library.CauseProgramFiles, Works: 1}, {Cause: library.CauseRefused, Refusal: "quality", Works: 1},
		{Cause: library.CauseSearchFailed, Works: 1}, {Cause: library.CauseWrongContent, Works: 1},
	}
	if !slices.Equal(counts, want) {
		t.Errorf("counts = %+v, want %+v", counts, want)
	}
	for cause, ids := range map[library.Cause][]int64{
		library.CauseDownloading: {1}, library.CauseNotReleased: {2}, library.CauseWrongContent: {3}, library.CauseWaiting: {4, 9},
		library.CauseDownloadFailed: {5}, library.CauseSearchFailed: {6}, library.CauseNothingFound: {7}, library.CauseRefused: {8},
		library.CauseNotSearched: {10, 14}, library.CauseBrokenAudio: {11}, library.CauseProgramFiles: {12}, library.CauseLossyAudio: {13},
	} {
		filter := causeFilter([]int64{3})
		filter.Cause = cause
		rows, err := works.List(t.Context(), filter, library.WorkCursor{}, 50)
		if err != nil {
			t.Fatal(err)
		}
		var got []int64
		for _, row := range rows {
			got = append(got, row.ID)
		}
		slices.Sort(got)
		if !slices.Equal(got, ids) {
			t.Errorf("%s lists %v, want %v", cause, got, ids)
		}
	}
	both, err := works.WantedCauses(t.Context(), causeFilter([]int64{3, 4}))
	if err != nil || !slices.Contains(both, library.CauseCount{Cause: library.CauseRefused, Refusal: "size", Works: 1}) {
		t.Errorf("both libraries = %+v, %v", both, err)
	}
}

func TestNearMisses_PagesTheRefusedItemsAndNoOthers(t *testing.T) {
	works := library.NewWorks(wantedByCause(t))
	filter := causeFilter([]int64{3, 4})
	first, err := works.NearMisses(t.Context(), filter, library.NearMissCursor{}, 1)
	if want := []library.NearMiss{{ItemID: 20, WorkID: 20, CategoryID: 4, Title: "Album 20", SearchedAt: 500}}; err != nil || !slices.Equal(first, want) {
		t.Fatalf("first page = %+v, %v; want %+v", first, err, want)
	}
	rest, err := works.NearMisses(t.Context(), filter, library.NearMissCursor{At: 500, ItemID: 20}, 10)
	if want := []library.NearMiss{{ItemID: 8, WorkID: 8, CategoryID: 3, Title: "Album 8", SearchedAt: 500}}; err != nil || !slices.Equal(rest, want) {
		t.Errorf("second page = %+v, %v; want %+v", rest, err, want)
	}
	own, err := works.NearMisses(t.Context(), causeFilter([]int64{3}), library.NearMissCursor{}, 10)
	if err != nil || !slices.Equal(own, rest) {
		t.Errorf("one library = %+v, %v; want only its own %+v", own, err, rest)
	}
}

func TestNoteSearch_KeepsTheNewestTwenty(t *testing.T) {
	opened := wantedByCause(t)
	desired := library.NewDesired(opened)
	for at := int64(1000); at < 1030; at++ {
		if err := desired.NoteSearch(t.Context(), 1, at, library.SearchNote{Result: library.SearchNothing}); err != nil {
			t.Fatal(err)
		}
	}
	var count, oldest int64
	if err := opened.Read().QueryRowContext(t.Context(), "SELECT COUNT(*), MIN(at) FROM item_search WHERE desired_item_id = 1").Scan(&count, &oldest); err != nil {
		t.Fatal(err)
	}
	if count != 20 || oldest != 1010 {
		t.Errorf("kept %d from %d, want 20 from 1010", count, oldest)
	}
}

// Both reads stay on indexes: a library of hundreds of thousands of items must not be scanned for one item or a count.
func TestCausesAndTimeline_ScanNoTable(t *testing.T) {
	opened := wantedByCause(t)
	plan, err := library.NewWorks(opened).ExplainWantedCauses(t.Context(), causeFilter([]int64{3}))
	if err != nil {
		t.Fatal(err)
	}
	queries, err := os.ReadFile("../../../queries/library/timeline.sql")
	if err != nil {
		t.Fatal(err)
	}
	argument := regexp.MustCompile(`sqlc\.arg\(\w+\)`)
	for _, query := range strings.Split(string(queries), "-- name: ")[1:] {
		name, statement, _ := strings.Cut(query, "\n")
		if !strings.Contains(name, "Timeline") {
			continue
		}
		statement = argument.ReplaceAllString(strings.TrimSpace(strings.Split(statement, ";")[0]), "?")
		arguments := make([]any, strings.Count(statement, "?"))
		for i := range arguments {
			arguments[i] = "[1,2]"
		}
		explained, err := opened.ExplainQueryPlan(t.Context(), statement, arguments...)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		plan += "\n" + explained
	}
	for _, line := range strings.Split(plan, "\n") {
		if strings.Contains(line, "SCAN") && !strings.Contains(line, "USING") && !strings.Contains(line, "json_each") && !strings.Contains(line, "SUBQUERY") && !strings.Contains(line, "(subquery") {
			t.Errorf("full scan: %s", line)
		}
	}
}

func TestTimeline_PagesNewestFirstAndHidesOtherLibraries(t *testing.T) {
	opened := wantedByCause(t)
	timeline := library.NewTimeline(library.NewDesired(opened))
	items, err := timeline.Items(t.Context(), 8)
	if err != nil || len(items) != 1 || items[8] != 3 {
		t.Fatalf("items = %v, %v", items, err)
	}
	all := func(int64) bool { return true }
	var seen []string
	cursor := library.StartOfTimeline
	for range 10 {
		events, err := timeline.Events(t.Context(), 8, items, all, cursor, 1)
		if err != nil {
			t.Fatal(err)
		}
		page := library.MergeTimeline(events, 1)
		if len(page) == 0 {
			break
		}
		seen = append(seen, fmt.Sprintf("%d %d %s", page[0].At, page[0].Kind, page[0].Code))
		cursor = library.TimelineCursor{At: page[0].At, Kind: page[0].Kind, ID: page[0].ID}
	}
	want := []string{"500 5 refused", "100 5 nothing", "1 7 "}
	if !slices.Equal(seen, want) {
		t.Errorf("events = %q, want %q", seen, want)
	}
	// A hidden library's items are not passed, so nothing of theirs is read.
	events, err := timeline.Events(t.Context(), 8, map[int64]int64{}, all, library.StartOfTimeline, 10)
	if err != nil || len(events) != 1 || events[0].Kind != library.TimelineAdded {
		t.Errorf("hidden = %+v, %v", events, err)
	}
}

// Two events of one second and source are told apart by id, and of one second by source, across a page break.
func TestTimelineCursor_Before(t *testing.T) {
	cursor := library.TimelineCursor{At: 50, Kind: library.TimelineBlocked, ID: 7}
	for _, each := range []struct {
		kind library.TimelineKind
		id   int64
	}{{library.TimelineImportCheck, 0}, {library.TimelineBlocked, 7}, {library.TimelineDownload, 1<<63 - 1}} {
		if at, id := cursor.Before(each.kind); at != 50 || id != each.id {
			t.Errorf("Before(%d) = %d %d, want 50 %d", each.kind, at, id, each.id)
		}
	}
}
