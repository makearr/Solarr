package library_test

import (
	"errors"
	"reflect"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// seedTranscode inserts files 1..6: id, size, first_seen_at and path chosen so every order differs.
func seedTranscode(t *testing.T) (library.TranscodeItems, *store.Store) {
	t.Helper()
	opened, _ := newLibrary(t)
	statements := []string{
		`INSERT INTO media_object (id, size_bytes, quick_hash, first_seen_at, kind) VALUES
		  (1, 300, 'a', 50, 'video'), (2, 100, 'b', 40, 'video'), (3, 200, 'c', 30, 'video'), (4, 200, 'd', 20, 'video'), (5, 50, 'e', 10, 'audio'), (6, 10, 'f', 5, 'book')`,
		`INSERT INTO library_path (media_object_id, root_folder_id, rel_path, link_kind, is_primary, created_at) VALUES
		  (1, 7, 'show b/e1.mkv', 'copy', 1, 1), (2, 7, 'show a/e1.mkv', 'copy', 1, 1), (3, 7, 'show a/e2.mkv', 'copy', 1, 1),
		  (4, 7, 'show c/e1.mkv', 'copy', 1, 1), (5, 8, 'album/t1.flac', 'copy', 1, 1), (6, 7, 'show c/book.epub', 'copy', 1, 1)`,
	}
	for _, statement := range statements {
		if _, err := opened.WriteDB().ExecContext(t.Context(), statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	return library.NewTranscodeItems(opened, clock.NewFakeAtEpoch()), opened
}

func judge(id int64, kind string, state library.TranscodeState) library.JudgedTranscodeItem {
	return library.JudgedTranscodeItem{MediaObjectID: id, CategoryID: 1, TargetID: 9, SetupRevision: 2, Kind: kind, State: state, ReasonsJSON: "[]"}
}

func assertCountersMatchRows(t *testing.T, items library.TranscodeItems, opened *store.Store, category int64) {
	t.Helper()
	truth, err := items.Counts(t.Context(), category)
	if err != nil {
		t.Fatal(err)
	}
	stored, err := library.NewCounters(opened).Counters(t.Context(), "category:1")
	if err != nil {
		t.Fatal(err)
	}
	for _, state := range library.TranscodeStates {
		if stored[library.TranscodeMetric(state)] != truth[state] {
			t.Errorf("counter %s = %d, rows say %d", state, stored[library.TranscodeMetric(state)], truth[state])
		}
	}
}

func TestTranscodeItems_JudgeCountsAndAReJudgeMovesTheCounterButNeverTouchesARunningItem(t *testing.T) {
	items, opened := seedTranscode(t)
	if err := items.Judge(t.Context(), []library.JudgedTranscodeItem{judge(1, "video", library.TranscodeNeeded), judge(2, "video", library.TranscodeNeeded), judge(5, "audio", library.TranscodeNotNeeded)}); err != nil {
		t.Fatal(err)
	}
	assertCountersMatchRows(t, items, opened, 1)
	if err := items.Transition(t.Context(), 1, library.TranscodeNeeded, library.TranscodeRunning, nil); err != nil {
		t.Fatal(err)
	}
	if err := items.Judge(t.Context(), []library.JudgedTranscodeItem{judge(1, "video", library.TranscodeNotNeeded), judge(2, "video", library.TranscodeBlocked)}); err != nil {
		t.Fatal(err)
	}
	got, _, _ := items.Get(t.Context(), 1)
	other, _, _ := items.Get(t.Context(), 2)
	if got.State != library.TranscodeRunning || other.State != library.TranscodeBlocked {
		t.Errorf("states = %s, %s; want running untouched and blocked", got.State, other.State)
	}
	assertCountersMatchRows(t, items, opened, 1)
}

func TestTranscodeItems_EveryTransitionKeepsTheCountersEqualToTheRows(t *testing.T) {
	items, opened := seedTranscode(t)
	if err := items.Judge(t.Context(), []library.JudgedTranscodeItem{judge(1, "video", library.TranscodeNeeded)}); err != nil {
		t.Fatal(err)
	}
	steps := []struct{ from, to library.TranscodeState }{
		{library.TranscodeNeeded, library.TranscodeRunning}, {library.TranscodeRunning, library.TranscodeNeeded}, {library.TranscodeNeeded, library.TranscodeRunning},
		{library.TranscodeRunning, library.TranscodeFailed}, {library.TranscodeFailed, library.TranscodeNeeded}, {library.TranscodeNeeded, library.TranscodeRunning},
		{library.TranscodeRunning, library.TranscodeDone}, {library.TranscodeDone, library.TranscodeNeeded}, {library.TranscodeNeeded, library.TranscodeBlocked},
		{library.TranscodeBlocked, library.TranscodeNotNeeded},
	}
	for _, step := range steps {
		if err := items.Transition(t.Context(), 1, step.from, step.to, func(item *library.TranscodeItem) { item.Attempts++ }); err != nil {
			t.Fatalf("%s to %s: %v", step.from, step.to, err)
		}
		assertCountersMatchRows(t, items, opened, 1)
	}
	if got, _, _ := items.Get(t.Context(), 1); got.Attempts != int64(len(steps)) || got.State != library.TranscodeNotNeeded {
		t.Errorf("item = %+v", got)
	}
}

func TestTranscodeItems_TransitionRefusesAWrongStateAndAMissingItemAndChangesNothing(t *testing.T) {
	items, opened := seedTranscode(t)
	_ = items.Judge(t.Context(), []library.JudgedTranscodeItem{judge(1, "video", library.TranscodeNeeded)})
	if err := items.Transition(t.Context(), 1, library.TranscodeRunning, library.TranscodeDone, nil); err == nil || !errorsIs(err, library.ErrTranscodeState) {
		t.Errorf("wrong from: %v", err)
	}
	if err := items.Transition(t.Context(), 99, library.TranscodeNeeded, library.TranscodeRunning, nil); err == nil || !errorsIs(err, library.ErrNoTranscodeItem) {
		t.Errorf("missing: %v", err)
	}
	assertCountersMatchRows(t, items, opened, 1)
}

func TestTranscodeItems_PickOrdersTieBreakByIdAndInterruptedComeFirst(t *testing.T) {
	items, _ := seedTranscode(t)
	var judged []library.JudgedTranscodeItem
	for _, id := range []int64{1, 2, 3, 4} {
		judged = append(judged, judge(id, "video", library.TranscodeNeeded))
	}
	if err := items.Judge(t.Context(), judged); err != nil {
		t.Fatal(err)
	}
	ids := func(order library.TranscodeOrder) []int64 {
		picks, err := items.Pick(t.Context(), order, 1, "video", 10)
		if err != nil {
			t.Fatal(err)
		}
		var out []int64
		for _, pick := range picks {
			out = append(out, pick.MediaObjectID)
		}
		return out
	}
	for order, want := range map[library.TranscodeOrder][]int64{
		library.OrderAlphabetical: {2, 3, 1, 4}, library.OrderLargest: {1, 3, 4, 2}, library.OrderSmallest: {2, 3, 4, 1},
		library.OrderOldest: {4, 3, 2, 1}, library.OrderNewest: {1, 2, 3, 4}, library.OrderFound: {1, 2, 3, 4},
	} {
		if got := ids(order); !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %v, want %v", order, got, want)
		}
	}
	if err := items.Transition(t.Context(), 4, library.TranscodeNeeded, library.TranscodeNeeded, func(item *library.TranscodeItem) { item.Interrupted = true }); err != nil {
		t.Fatal(err)
	}
	if got := ids(library.OrderAlphabetical); got[0] != 4 {
		t.Errorf("interrupted item not first: %v", got)
	}
	far, err := items.PickFarAway(t.Context(), 1, "video", 7, "show c/", 10)
	if err != nil || len(far) != 3 || far[0].MediaObjectID != 1 || far[2].MediaObjectID != 2 {
		t.Errorf("far away = %+v, %v; want the far end outside show c", far, err)
	}
	if limited, _ := items.Pick(t.Context(), library.OrderAlphabetical, 1, "video", 2); len(limited) != 2 {
		t.Errorf("limit ignored: %d", len(limited))
	}
}

func TestTranscodeItems_ObjectsToAnalyzeSkipsJudgedRowsOfThisTargetAndPages(t *testing.T) {
	items, _ := seedTranscode(t)
	_ = items.Judge(t.Context(), []library.JudgedTranscodeItem{judge(1, "video", library.TranscodeNeeded)})
	page, err := items.ObjectsToAnalyze(t.Context(), library.AnalyzeScope{CategoryID: 1, RootIDs: []int64{7, 8}, TakesUnowned: true}, 9, 2, 0, 2)
	if err != nil || len(page) != 2 || page[0].MediaObjectID != 2 || page[1].MediaObjectID != 3 || page[0].RelPath != "show a/e1.mkv" {
		t.Fatalf("page = %+v, %v; want files 2 and 3 (1 is judged)", page, err)
	}
	next, _ := items.ObjectsToAnalyze(t.Context(), library.AnalyzeScope{CategoryID: 1, RootIDs: []int64{7, 8}, TakesUnowned: true}, 9, 2, page[1].MediaObjectID, 10)
	if len(next) != 3 || next[0].MediaObjectID != 4 || next[1].Kind != "audio" || next[2].Kind != "book" {
		t.Errorf("next = %+v; want 4, the audio file and the book (a comics library judges books; the service skips them elsewhere)", next)
	}
	stale, _ := items.ObjectsToAnalyze(t.Context(), library.AnalyzeScope{CategoryID: 1, RootIDs: []int64{7}, TakesUnowned: true}, 9, 3, 0, 10)
	if len(stale) != 5 || stale[0].MediaObjectID != 1 {
		t.Errorf("a new revision must re-judge file 1 too: %+v", stale)
	}
	if other, _ := items.ObjectsToAnalyze(t.Context(), library.AnalyzeScope{CategoryID: 1, RootIDs: []int64{8}, TakesUnowned: true}, 9, 2, 0, 10); len(other) != 1 || other[0].MediaObjectID != 5 {
		t.Errorf("roots filter = %+v", other)
	}
}

func TestTranscodeItems_ListFiltersByStateKindAndSearchWithACursor(t *testing.T) {
	items, _ := seedTranscode(t)
	_ = items.Judge(t.Context(), []library.JudgedTranscodeItem{judge(1, "video", library.TranscodeNeeded), judge(2, "video", library.TranscodeFailed), judge(5, "audio", library.TranscodeNeeded)})
	list := func(filter library.TranscodeFilter) []int64 {
		filter.PageSize = 10
		rows, err := items.List(t.Context(), filter)
		if err != nil {
			t.Fatal(err)
		}
		var out []int64
		for _, row := range rows {
			out = append(out, row.Item.MediaObjectID)
		}
		return out
	}
	if got := list(library.TranscodeFilter{}); !reflect.DeepEqual(got, []int64{1, 2, 5}) {
		t.Errorf("all = %v", got)
	}
	if got := list(library.TranscodeFilter{State: library.TranscodeNeeded, Kind: "audio"}); !reflect.DeepEqual(got, []int64{5}) {
		t.Errorf("needed audio = %v", got)
	}
	if got := list(library.TranscodeFilter{Search: "SHOW A"}); !reflect.DeepEqual(got, []int64{2}) {
		t.Errorf("search = %v", got)
	}
	if got := list(library.TranscodeFilter{AfterID: 2}); !reflect.DeepEqual(got, []int64{5}) {
		t.Errorf("cursor = %v", got)
	}
}

func TestTranscodeItems_ListSortedFollowsTheChosenOrderByPosition(t *testing.T) {
	items, _ := seedTranscode(t)
	_ = items.Judge(t.Context(), []library.JudgedTranscodeItem{judge(1, "video", library.TranscodeNeeded), judge(2, "video", library.TranscodeFailed), judge(5, "audio", library.TranscodeNeeded)})
	paths := func(filter library.TranscodeFilter) []string {
		rows, err := items.List(t.Context(), filter)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, row := range rows {
			out = append(out, row.RelPath)
		}
		return out
	}
	ascending := paths(library.TranscodeFilter{Sort: "path", PageSize: 10})
	descending := paths(library.TranscodeFilter{Sort: "path", Descending: true, PageSize: 10})
	if len(ascending) != 3 || !slices.IsSorted(ascending) {
		t.Fatalf("ascending = %v, want three paths in order", ascending)
	}
	slices.Reverse(descending)
	if !reflect.DeepEqual(ascending, descending) {
		t.Errorf("descending reversed = %v, want %v", descending, ascending)
	}
	if got := paths(library.TranscodeFilter{Sort: "path", PageSize: 10, Offset: 2}); !reflect.DeepEqual(got, ascending[2:]) {
		t.Errorf("from position 2 = %v, want %v", got, ascending[2:])
	}
}

func TestTranscodeItems_ResetFailedMovesOnlyThatTargetsFailedItemsAndTheCounters(t *testing.T) {
	items, opened := seedTranscode(t)
	other := judge(3, "video", library.TranscodeFailed)
	other.TargetID = 4
	_ = items.Judge(t.Context(), []library.JudgedTranscodeItem{judge(1, "video", library.TranscodeFailed), judge(2, "video", library.TranscodeDone), other})
	_ = items.Transition(t.Context(), 1, library.TranscodeFailed, library.TranscodeFailed, func(item *library.TranscodeItem) { item.Attempts, item.FailureCode = 3, "error" })
	if err := items.ResetFailed(t.Context(), 9); err != nil {
		t.Fatal(err)
	}
	one, _, _ := items.Get(t.Context(), 1)
	three, _, _ := items.Get(t.Context(), 3)
	if one.State != library.TranscodeNeeded || one.Attempts != 0 || one.FailureCode != "" || three.State != library.TranscodeFailed {
		t.Errorf("one = %+v, three = %+v", one, three)
	}
	assertCountersMatchRows(t, items, opened, 1)
}

func TestTranscodeItems_ADeletedFileLeavesDriftThatReconcileCorrects(t *testing.T) {
	items, opened := seedTranscode(t)
	_ = items.Judge(t.Context(), []library.JudgedTranscodeItem{judge(1, "video", library.TranscodeNeeded), judge(2, "video", library.TranscodeNeeded)})
	if _, err := opened.WriteDB().ExecContext(t.Context(), `DELETE FROM media_object WHERE id = 2`); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := items.Get(t.Context(), 2); ok {
		t.Fatal("the item survived its file")
	}
	corrections, err := items.ReconcileCounters(t.Context(), []library.ReconcileScope{{Scope: "category:1", CategoryID: 1}})
	if err != nil || corrections[0].Metric != "transcode.needed" || corrections[0].Was != 2 || corrections[0].Now != 1 {
		t.Fatalf("corrections = %+v, %v; want needed corrected from 2 to 1 (never-written metrics are seeded at zero)", corrections, err)
	}
	assertCountersMatchRows(t, items, opened, 1)
}

func TestTranscodeItems_ResultJournalRunningAndHealthRoundTrip(t *testing.T) {
	items, opened := seedTranscode(t)
	_ = items.Judge(t.Context(), []library.JudgedTranscodeItem{judge(1, "video", library.TranscodeNeeded)})
	_ = items.Transition(t.Context(), 1, library.TranscodeNeeded, library.TranscodeRunning, func(item *library.TranscodeItem) { item.LastRunSeq = 4; item.Lane = "cpu" })
	if err := items.SetJournal(t.Context(), 1, "placing", "/work/1.mp4", 0); err != nil {
		t.Fatal(err)
	}
	running, _ := items.Running(t.Context())
	journalled, _ := items.Journalled(t.Context())
	if len(running) != 1 || running[0].LastRunSeq != 4 || len(journalled) != 1 || journalled[0].ReplaceStage != "placing" || journalled[0].State != library.TranscodeRunning || journalled[0].WorkPath != "/work/1.mp4" {
		t.Fatalf("running = %+v, journalled = %+v", running, journalled)
	}
	if _, err := opened.WriteDB().ExecContext(t.Context(), `INSERT INTO recycle_bin (id, original_path, recycled_path, reason, size_bytes, recycled_at, expires_at, media_object_id) VALUES (3, '/a', '/r/a', 'transcoded', 700, 10, 99, 1), (4, '/b', '/r/b', 'transcoded', 300, 5, 99, NULL), (5, '/c', '/r/c', 'replaced', 900, 1, 99, NULL)`); err != nil {
		t.Fatal(err)
	}
	if err := items.SetResult(t.Context(), 1, library.TranscodeResult{OriginalRecycleID: 3, OriginalSizeBytes: 700, ResultSizeBytes: 200, ResultRatioPct: 100, Engine: "software", EncodeSeconds: 60, FinishedAt: 77}); err != nil {
		t.Fatal(err)
	}
	if err := items.SetJournal(t.Context(), 1, "", "", 3); err != nil {
		t.Fatal(err)
	}
	got, _, _ := items.Get(t.Context(), 1)
	if got.ResultSizeBytes != 200 || got.OriginalRecycleID != 3 || got.FinishedAt != 77 || got.Engine != "software" || got.ReplaceStage != "" {
		t.Errorf("item = %+v", got)
	}
	if kept, _ := items.OriginalsKept(t.Context()); kept != 1000 {
		t.Errorf("kept = %d, want the two transcoded originals", kept)
	}
	if count, next, _ := items.OriginalsHeld(t.Context()); count != 2 || next != 99 {
		t.Errorf("held = %d next %d, want the two transcoded originals expiring at 99", count, next)
	}
	if expiries, _ := items.OriginalExpiries(t.Context(), []int64{3, 5, 77}); !reflect.DeepEqual(expiries, map[int64]int64{3: 99, 5: 99}) {
		t.Errorf("expiries = %v", expiries)
	}
	if oldest, _ := items.OldestOriginals(t.Context(), 1); len(oldest) != 1 || oldest[0].RecycleID != 4 {
		t.Errorf("oldest = %+v", oldest)
	}
	health, _ := items.Health(t.Context(), "video")
	if health.Mode != "ok" {
		t.Fatalf("default health = %+v", health)
	}
	want := library.TranscodeHealth{Kind: "video", ConsecutiveFailures: 3, Mode: "backoff", BackoffStep: 2, BackoffUntil: 5000, LastFailedID: 8, LastError: "boom", RunSeq: 12}
	if err := items.SaveHealth(t.Context(), want); err != nil {
		t.Fatal(err)
	}
	if got, _ := items.Health(t.Context(), "video"); got != want {
		t.Errorf("health = %+v, want %+v", got, want)
	}
}

func TestTranscodeItems_RestoreBytesPutsTheOriginalBackAndRestsTheItemInOneTransaction(t *testing.T) {
	items, opened := seedTranscode(t)
	_ = items.Judge(t.Context(), []library.JudgedTranscodeItem{judge(1, "video", library.TranscodeNeeded)})
	_ = items.Transition(t.Context(), 1, library.TranscodeNeeded, library.TranscodeRunning, nil)
	if err := items.ReplaceBytes(t.Context(), library.ReplacedFile{
		MediaObjectID: 1, RootFolderID: 7, OldRelPath: "show b/e1.mkv", NewRelPath: "show b/e1.mp4", SizeBytes: 120, QuickHash: "new",
		Result: library.TranscodeResult{OriginalSizeBytes: 300, ResultSizeBytes: 120, Engine: "software", FinishedAt: 99},
	}); err != nil {
		t.Fatal(err)
	}
	_ = items.SetJournal(t.Context(), 1, "restoring", "", 0)
	err := items.RestoreBytes(t.Context(), library.RestoredFile{
		MediaObjectID: 1, RootFolderID: 7, ResultRelPath: "show b/e1.mp4", OriginalRel: "show b/e1.mkv", SizeBytes: 300, QuickHash: "old", ReasonsJSON: `[{"code":"restored_by_user","stream":-1}]`,
	})
	if err != nil {
		t.Fatal(err)
	}
	var size int64
	var hash, path string
	read := opened.Read()
	_ = read.QueryRowContext(t.Context(), `SELECT size_bytes, quick_hash FROM media_object WHERE id = 1`).Scan(&size, &hash)
	_ = read.QueryRowContext(t.Context(), `SELECT rel_path FROM library_path WHERE media_object_id = 1`).Scan(&path)
	item, _, _ := items.Get(t.Context(), 1)
	if size != 300 || hash != "old" || path != "show b/e1.mkv" {
		t.Errorf("size %d hash %q path %q, want the original's", size, hash, path)
	}
	if item.State != library.TranscodeNotNeeded || item.ReplaceStage != "" || item.OriginalRecycleID != 0 || item.ResultSizeBytes != 0 || item.FinishedAt != 0 || item.ReasonsJSON != `[{"code":"restored_by_user","stream":-1}]` {
		t.Errorf("item = %+v, want a resting item with no result and no journal", item)
	}
	assertCountersMatchRows(t, items, opened, 1)
	if err := items.RestoreBytes(t.Context(), library.RestoredFile{MediaObjectID: 1, RootFolderID: 7, ResultRelPath: "x", OriginalRel: "x"}); !errorsIs(err, library.ErrTranscodeState) {
		t.Errorf("a second restore = %v, want a refusal", err)
	}
}

func errorsIs(err, target error) bool { return errors.Is(err, target) }

func TestTranscodeItems_FactsReadTheMeasuredAttributesAndFlagAFileNeverMeasured(t *testing.T) {
	items, opened := seedTranscode(t)
	statements := []string{
		`INSERT INTO media_attributes (id, attr_hash, video_codec, hdr, audio_codec, audio_channels, bit_depth, languages, subtitles, frame_rate, scan_type, container, sample_rate)
		 VALUES (1, 'h1', 'h265', 'hdr10', 'aac', '5.1', 10, '["en","de"]', '["fr"]', 23.976, 'progressive', 'matroska,webm', 48000)`,
		`UPDATE media_object SET measured_attributes_id = 1, duration_ms = 5000, width = 1920, height = 800, video_bitrate = 4000000, overall_bitrate = 4500000 WHERE id = 1`,
	}
	for _, statement := range statements {
		if _, err := opened.WriteDB().ExecContext(t.Context(), statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	got, err := items.Facts(t.Context(), []int64{1, 2})
	if err != nil {
		t.Fatal(err)
	}
	want := map[int64]library.ObjectFacts{
		1: {
			MediaObjectID: 1, SizeBytes: 300, DurationMs: 5000, Width: 1920, Height: 800, VideoBitrate: 4000000, OverallBitrate: 4500000, Measured: true,
			VideoCodec: "h265", HDR: "hdr10", AudioCodec: "aac", AudioChannels: "5.1", ScanType: "progressive", Container: "matroska,webm",
			BitDepth: 10, SampleRate: 48000, FrameRate: 23.976, AudioLanguages: []string{"en", "de"}, SubtitleLanguages: []string{"fr"},
		},
		2: {MediaObjectID: 2, SizeBytes: 100},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Facts = %+v\nwant %+v", got, want)
	}
}

func TestTranscodeItems_ReplaceBytesGivesTheObjectItsNewBytesAndPathAndFinishesTheItemTogether(t *testing.T) {
	items, opened := seedTranscode(t)
	if err := items.Judge(t.Context(), []library.JudgedTranscodeItem{judge(1, "video", library.TranscodeNeeded)}); err != nil {
		t.Fatal(err)
	}
	if err := items.Transition(t.Context(), 1, library.TranscodeNeeded, library.TranscodeRunning, nil); err != nil {
		t.Fatal(err)
	}
	err := items.ReplaceBytes(t.Context(), library.ReplacedFile{
		MediaObjectID: 1, RootFolderID: 7, OldRelPath: "show b/e1.mkv", NewRelPath: "show b/e1.mp4", SizeBytes: 120, QuickHash: "new",
		Result: library.TranscodeResult{OriginalSizeBytes: 300, ResultSizeBytes: 120, ResultRatioPct: 40, Engine: "software", FinishedAt: 99},
	})
	if err != nil {
		t.Fatal(err)
	}
	var size int64
	var hash, path string
	read := opened.Read()
	if err := read.QueryRowContext(t.Context(), `SELECT size_bytes, quick_hash FROM media_object WHERE id = 1`).Scan(&size, &hash); err != nil {
		t.Fatal(err)
	}
	if err := read.QueryRowContext(t.Context(), `SELECT rel_path FROM library_path WHERE media_object_id = 1`).Scan(&path); err != nil {
		t.Fatal(err)
	}
	item, _, _ := items.Get(t.Context(), 1)
	if size != 120 || hash != "new" || path != "show b/e1.mp4" || item.State != library.TranscodeDone || item.ResultSizeBytes != 120 || item.FinishedAt != 99 {
		t.Errorf("size %d hash %q path %q item %+v, want the converted bytes at the new path and a done item", size, hash, path, item)
	}
	assertCountersMatchRows(t, items, opened, 1)
}

func TestTranscodeItems_AFailedFileJudgedAgainstANewSetupRevisionStartsOverButTheSameRevisionKeepsItsAttempts(t *testing.T) {
	items, _ := seedTranscode(t)
	if err := items.Judge(t.Context(), []library.JudgedTranscodeItem{judge(1, "video", library.TranscodeNeeded)}); err != nil {
		t.Fatal(err)
	}
	_ = items.Transition(t.Context(), 1, library.TranscodeNeeded, library.TranscodeRunning, nil)
	_ = items.Transition(t.Context(), 1, library.TranscodeRunning, library.TranscodeFailed, func(item *library.TranscodeItem) {
		item.Attempts, item.Pass, item.FailureCode = 3, 2, "error"
	})
	if err := items.Judge(t.Context(), []library.JudgedTranscodeItem{judge(1, "video", library.TranscodeNeeded)}); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := items.Get(t.Context(), 1); got.Attempts != 3 || got.Pass != 2 {
		t.Errorf("same revision: attempts %d pass %d, want 3 and 2 kept", got.Attempts, got.Pass)
	}
	again := judge(1, "video", library.TranscodeNeeded)
	again.SetupRevision = 3
	if err := items.Judge(t.Context(), []library.JudgedTranscodeItem{again}); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := items.Get(t.Context(), 1); got.Attempts != 0 || got.Pass != 0 || got.FailureCode != "" || got.State != library.TranscodeNeeded {
		t.Errorf("new revision: %+v, want needed with attempts, pass and failure cleared", got)
	}
}

func TestTranscodeItems_AReAnalysisLeavesAFinishedItemDone(t *testing.T) {
	items, opened := seedTranscode(t)
	_ = items.Judge(t.Context(), []library.JudgedTranscodeItem{judge(1, "video", library.TranscodeDone)})
	stale, err := items.ObjectsToAnalyze(t.Context(), library.AnalyzeScope{CategoryID: 1, RootIDs: []int64{7}, TakesUnowned: true}, 9, 3, 0, 10)
	if err != nil || len(stale) != 4 || stale[0].MediaObjectID != 2 {
		t.Errorf("a finished file is never re-selected: %+v, %v", stale, err)
	}
	if err := items.Judge(t.Context(), []library.JudgedTranscodeItem{judge(1, "video", library.TranscodeNotNeeded)}); err != nil {
		t.Fatal(err)
	}
	item, _, _ := items.Get(t.Context(), 1)
	if item.State != library.TranscodeDone {
		t.Errorf("state = %s; want done", item.State)
	}
	assertCountersMatchRows(t, items, opened, 1)
}

func TestTranscodeItems_PathsAnswerTheLivePathAndNotTheOnesTheFileLeftBehind(t *testing.T) {
	items, opened := seedTranscode(t)
	if _, err := opened.WriteDB().ExecContext(t.Context(), `UPDATE library_path SET missing_since = 5 WHERE media_object_id = 2`); err != nil {
		t.Fatal(err)
	}
	if _, err := opened.WriteDB().ExecContext(t.Context(), `INSERT INTO library_path (media_object_id, root_folder_id, rel_path, link_kind, is_primary, created_at) VALUES (2, 7, 'show a/moved.mkv', 'copy', 0, 2)`); err != nil {
		t.Fatal(err)
	}
	got, err := items.Paths(t.Context(), 2)
	if err != nil || len(got) != 1 || got[0].RelPath != "show a/moved.mkv" || got[0].Missing {
		t.Errorf("paths = %+v, %v; want only the live path", got, err)
	}
	if _, err := opened.WriteDB().ExecContext(t.Context(), `UPDATE library_path SET missing_since = 6 WHERE media_object_id = 2`); err != nil {
		t.Fatal(err)
	}
	got, _ = items.Paths(t.Context(), 2)
	if len(got) != 2 || !got[0].Missing || !got[1].Missing {
		t.Errorf("paths = %+v; want both, marked missing, when none is live", got)
	}
}

// A file on a read-only root is converted onto a writable one: the converted file takes the original's place in the
// item and the work, the original keeps its path and its row, and only the converted one is an item's file.
func TestTranscodeItems_AddConvertedCopyGivesTheCopyTheOriginalsPlaceAndLeavesTheOriginalUntouched(t *testing.T) {
	items, opened := seedTranscode(t)
	work := createWork(t, opened, "tv", "Show")
	item20 := createDesiredInCategory(t, opened, work.ID, 1)
	attach(t, opened, item20.ID, 1, "primary", "s01:e01")
	if _, err := opened.WriteDB().ExecContext(t.Context(), `INSERT INTO work_file (work_id, media_object_id, first_seen_at) VALUES (?, 1, 1)`, work.ID); err != nil {
		t.Fatal(err)
	}
	if err := items.Judge(t.Context(), []library.JudgedTranscodeItem{judge(1, "video", library.TranscodeNeeded)}); err != nil {
		t.Fatal(err)
	}
	if err := items.Transition(t.Context(), 1, library.TranscodeNeeded, library.TranscodeRunning, nil); err != nil {
		t.Fatal(err)
	}

	created, err := items.AddConvertedCopy(t.Context(), library.ConvertedCopy{
		OriginalID: 1, RootFolderID: 9, RelPath: "show b/e1.mp4", SizeBytes: 120, QuickHash: "converted",
		Result: library.TranscodeResult{OriginalSizeBytes: 300, ResultSizeBytes: 120, ResultRatioPct: 40, Engine: "software", FinishedAt: 99},
	})
	if err != nil {
		t.Fatal(err)
	}

	type fileRole struct {
		Object int64
		Role   string
	}
	var roles []fileRole
	rows, err := opened.Read().QueryContext(t.Context(), `SELECT media_object_id, role FROM desired_item_file WHERE desired_item_id = ? ORDER BY media_object_id`, item20.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var one fileRole
		if err := rows.Scan(&one.Object, &one.Role); err != nil {
			t.Fatal(err)
		}
		roles = append(roles, one)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if want := []fileRole{{1, "original"}, {created, "primary"}}; !reflect.DeepEqual(roles, want) {
		t.Errorf("item files = %+v, want the original demoted and the copy primary %+v", roles, want)
	}
	var originalPaths, copyWorks int
	read := opened.Read()
	if err := read.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM library_path WHERE media_object_id = 1 AND root_folder_id = 7 AND rel_path = 'show b/e1.mkv' AND missing_since IS NULL`).Scan(&originalPaths); err != nil {
		t.Fatal(err)
	}
	if err := read.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM work_file WHERE work_id = ? AND media_object_id = ?`, work.ID, created).Scan(&copyWorks); err != nil {
		t.Fatal(err)
	}
	item, _, _ := items.Get(t.Context(), 1)
	if originalPaths != 1 || copyWorks != 1 || item.State != library.TranscodeDone || item.ResultSizeBytes != 120 {
		t.Errorf("original paths %d, copy in work %d, item %+v; want the original's path kept, the copy in the work, a done item", originalPaths, copyWorks, item)
	}
	rates, err := library.NewWorks(opened).FileRates(t.Context(), 1)
	if err != nil || len(rates) != 1 || rates[0].MediaObjectID != created {
		t.Errorf("rates = %+v (%v), want only the converted copy judged", rates, err)
	}
	assertCountersMatchRows(t, items, opened, 1)
}

// The read-only original of a conversion is not reported as a duplicate of its converted copy.
func TestTranscodeItems_TheKeptOriginalIsNotASimilarVideoOfItsCopy(t *testing.T) {
	items, opened := seedTranscode(t)
	work := createWork(t, opened, "tv", "Show")
	item := createDesiredInCategory(t, opened, work.ID, 1)
	attach(t, opened, item.ID, 1, "primary", "s01:e01")
	for _, statement := range []string{
		`INSERT INTO work_file (work_id, media_object_id, first_seen_at) VALUES (` + strconv.FormatInt(work.ID, 10) + `, 1, 1)`,
		`UPDATE media_object SET phash = 77 WHERE id = 1`,
		`INSERT INTO video_frame_hash (media_object_id, frames, algorithm_version) VALUES (1, x'00', ` + strconv.Itoa(library.VideoHashVersion) + `)`,
	} {
		if _, err := opened.WriteDB().ExecContext(t.Context(), statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	rows, err := librarydb.New(opened.Read()).ListHashedVideos(t.Context(), library.VideoHashVersion)
	if err != nil || len(rows) != 1 {
		t.Fatalf("before the conversion: %d hashed videos (%v), want the one", len(rows), err)
	}
	if err := items.Judge(t.Context(), []library.JudgedTranscodeItem{judge(1, "video", library.TranscodeNeeded)}); err != nil {
		t.Fatal(err)
	}
	if err := items.Transition(t.Context(), 1, library.TranscodeNeeded, library.TranscodeRunning, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := items.AddConvertedCopy(t.Context(), library.ConvertedCopy{OriginalID: 1, RootFolderID: 9, RelPath: "show b/e1.mp4", SizeBytes: 120, QuickHash: "c"}); err != nil {
		t.Fatal(err)
	}
	rows, err = librarydb.New(opened.Read()).ListHashedVideos(t.Context(), library.VideoHashVersion)
	if err != nil || len(rows) != 0 {
		t.Errorf("after the conversion: %d hashed videos (%v), want none: the original is kept out of the duplicate screens", len(rows), err)
	}
}

// What idet found is kept with the file for the size it was measured at; a file that changed size is measured again.
func TestTranscodeItems_InterlaceIsKeptPerFileAndSize(t *testing.T) {
	items, _ := seedTranscode(t)
	if _, found, err := items.Interlace(t.Context(), 1, 300); err != nil || found {
		t.Fatalf("a file never measured: found %v, %v", found, err)
	}
	if err := items.SetInterlace(t.Context(), 1, 300, true); err != nil {
		t.Fatal(err)
	}
	if interlaced, found, err := items.Interlace(t.Context(), 1, 300); err != nil || !found || !interlaced {
		t.Errorf("same size: interlaced %v found %v (%v), want kept as interlaced", interlaced, found, err)
	}
	if _, found, _ := items.Interlace(t.Context(), 1, 999); found {
		t.Error("a file at another size reused the old answer")
	}
	if err := items.SetInterlace(t.Context(), 1, 999, false); err != nil {
		t.Fatal(err)
	}
	if interlaced, found, _ := items.Interlace(t.Context(), 1, 999); !found || interlaced {
		t.Errorf("after measuring again: interlaced %v found %v, want progressive", interlaced, found)
	}
}

// The kept original occupies space on its own root and is counted there; the converted copy is counted on its root; the item
// itself holds one file, so its size and completeness count it once.
func TestTranscodeItems_TheKeptOriginalIsCountedOnItsRootAndTheItemCountsOneFile(t *testing.T) {
	items, opened := seedTranscode(t)
	work := createWork(t, opened, "tv", "Show")
	item := createDesiredInCategory(t, opened, work.ID, 1)
	attach(t, opened, item.ID, 1, "primary", "s01:e01")
	if err := items.Judge(t.Context(), []library.JudgedTranscodeItem{judge(1, "video", library.TranscodeNeeded)}); err != nil {
		t.Fatal(err)
	}
	if err := items.Transition(t.Context(), 1, library.TranscodeNeeded, library.TranscodeRunning, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := items.AddConvertedCopy(t.Context(), library.ConvertedCopy{OriginalID: 1, RootFolderID: 9, RelPath: "show b/e1.mp4", SizeBytes: 120, QuickHash: "c"}); err != nil {
		t.Fatal(err)
	}
	reader := librarydb.New(opened.Read())
	rows, err := reader.CountLibraryPathsByRootFolder(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	files := map[int64]int64{}
	for _, row := range rows {
		files[row.RootFolderID] = row.Total
	}
	// Root 7 holds files 1 to 4 and 6 of the fixture, the original among them; root 9 holds only the copy.
	if files[7] != 5 || files[9] != 1 {
		t.Errorf("files per root = %v, want root 7 still counting the kept original (5) and root 9 the copy (1)", files)
	}
	bytes7, err1 := reader.RootLibraryBytes(t.Context(), 7)
	bytes9, err2 := reader.RootLibraryBytes(t.Context(), 9)
	if err1 != nil || err2 != nil || bytes7 != 300+100+200+200+10 || bytes9 != 120 {
		t.Errorf("bytes per root = %d, %d (%v, %v), want the original's 300 still counted on root 7 and 120 on root 9", bytes7, bytes9, err1, err2)
	}
	var primaries int
	if err := opened.Read().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM desired_item_file WHERE desired_item_id = ? AND role = 'primary'`, item.ID).Scan(&primaries); err != nil || primaries != 1 {
		t.Errorf("the item holds %d primary files (%v), want one", primaries, err)
	}
}

// An item holding a converted copy and its read-only original offers the copy to the player, judges and cuts off by the
// copy, renames the copy on its own root and nothing on the read-only one, and a rescan of both roots changes none of it.
func TestTranscodeItems_TheWritableCopyIsWhatPlayerJudgeAndRenameSeeAndARescanLeavesItSo(t *testing.T) {
	items, opened := seedTranscode(t)
	work := createWork(t, opened, "movie", "Odd Film")
	item := createDesired(t, opened, work.ID, "SET", 1)
	attach(t, opened, item.ID, 1, "primary", "")
	if _, err := opened.WriteDB().ExecContext(t.Context(), `INSERT INTO work_file (work_id, media_object_id, first_seen_at) VALUES (?, 1, 1)`, work.ID); err != nil {
		t.Fatal(err)
	}
	if err := items.Judge(t.Context(), []library.JudgedTranscodeItem{judge(1, "video", library.TranscodeNeeded)}); err != nil {
		t.Fatal(err)
	}
	if err := items.Transition(t.Context(), 1, library.TranscodeNeeded, library.TranscodeRunning, nil); err != nil {
		t.Fatal(err)
	}
	copyID, err := items.AddConvertedCopy(t.Context(), library.ConvertedCopy{OriginalID: 1, RootFolderID: 9, RelPath: "show b/e1.mp4", SizeBytes: 120, QuickHash: "c"})
	if err != nil {
		t.Fatal(err)
	}

	check := func(stage string) {
		t.Helper()
		detail, err := library.NewWorks(opened).Detail(t.Context(), work.ID)
		if err != nil {
			t.Fatal(err)
		}
		var played []int64
		for _, file := range detail.Files {
			played = append(played, file.MediaObjectID)
		}
		if !reflect.DeepEqual(played, []int64{copyID}) {
			t.Errorf("%s: the player is offered %v, want only the converted copy %d", stage, played, copyID)
		}
		held, err := library.NewDesired(opened).ItemsForFile(t.Context(), 1)
		if err != nil || len(held) != 1 || held[0].Role != "original" {
			t.Errorf("%s: the original's memberships = %+v (%v), want the single one with role original", stage, held, err)
		}
		primary, err := library.NewDesired(opened).ItemsForFile(t.Context(), copyID)
		if err != nil || len(primary) != 1 || primary[0].Role != "primary" {
			t.Errorf("%s: the copy's memberships = %+v (%v), want the single one with role primary", stage, primary, err)
		}
		onReadOnly, err := library.NewPhysical(opened).RenameFilesOnRoot(t.Context(), 1, 7, work.ID)
		if err != nil || len(onReadOnly) != 0 {
			t.Errorf("%s: a rename on the read-only root lists %d files (%v), want none", stage, len(onReadOnly), err)
		}
		onWritable, err := library.NewPhysical(opened).RenameFilesOnRoot(t.Context(), 1, 9, work.ID)
		if err != nil || len(onWritable) != 1 || onWritable[0].MediaObjectID != copyID {
			t.Errorf("%s: a rename on the writable root lists %+v (%v), want the copy", stage, onWritable, err)
		}
		rates, err := library.NewWorks(opened).FileRates(t.Context(), 1)
		if err != nil || len(rates) != 1 || rates[0].MediaObjectID != copyID {
			t.Errorf("%s: judged files = %+v (%v), want only the copy", stage, rates, err)
		}
		traits, err := library.NewWorks(opened).TraitsInCategory(t.Context(), 1)
		if err != nil {
			t.Fatal(err)
		}
		seen := 0
		for _, one := range traits {
			if one.WorkID == work.ID {
				seen++
			}
		}
		if seen != 1 {
			t.Errorf("%s: the work is listed %d times for the library check, want once", stage, seen)
		}
	}
	check("after the conversion")

	// A full rescan registers every file of both roots again and the scan's own attach calls place them.
	physical := library.NewPhysical(opened)
	for _, scan := range []struct {
		root   int64
		rel    string
		size   int64
		hash   string
		object int64
	}{{7, "show b/e1.mkv", 300, "a", 1}, {9, "show b/e1.mp4", 120, "c", copyID}} {
		registered, err := physical.RegisterBatch(t.Context(), scan.root, []library.PhysicalFile{{RelPath: scan.rel, SizeBytes: scan.size, QuickHash: scan.hash, FirstSeenAt: time.Unix(5, 0)}})
		if err != nil || len(registered) != 1 || registered[0].MediaObjectID != scan.object {
			t.Fatalf("rescan of %s: %+v (%v), want the same object %d", scan.rel, registered, err, scan.object)
		}
	}
	if _, err := library.NewSeries(opened).AttachWholeFiles(t.Context(), time.Unix(5, 0), work.ID, 7, []int64{1}); err != nil {
		t.Fatal(err)
	}
	if err := library.NewDesired(opened).RecordAlignment(t.Context(), item.ID, work.ID, []library.AlignedFile{{MediaObjectID: 1, MediaRef: ""}}, 5); err != nil {
		t.Fatal(err)
	}
	check("after a full rescan")
}

func TestTranscodeItems_PickByDistanceToTheTargetBitrate(t *testing.T) {
	items, _ := seedTranscode(t)
	var judged []library.JudgedTranscodeItem
	for id, figures := range map[int64]struct {
		ratio  int64
		format bool
	}{1: {250, false}, 2: {90, true}, 3: {100, true}, 4: {150, true}, 5: {0, true}} {
		item := judge(id, "video", library.TranscodeNeeded)
		item.SizeRatioPct, item.FormatOnly = figures.ratio, figures.format
		judged = append(judged, item)
	}
	if err := items.Judge(t.Context(), judged); err != nil {
		t.Fatal(err)
	}
	ids := func(order library.TranscodeOrder) []int64 {
		picks, err := items.Pick(t.Context(), order, 1, "video", 10)
		if err != nil {
			t.Fatal(err)
		}
		var out []int64
		for _, pick := range picks {
			out = append(out, pick.MediaObjectID)
		}
		return out
	}
	// Item 4 needs only a format change but sits over the target; item 5's bitrate is unknown.
	for order, want := range map[library.TranscodeOrder][]int64{
		library.OrderMostOverTarget:   {1, 4, 3, 2, 5},
		library.OrderLeastUnderTarget: {3, 2, 5, 4, 1},
	} {
		if got := ids(order); !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %v, want %v", order, got, want)
		}
	}
}

func TestTranscodeItems_RecentIsNewestFinishedFirstAndByIDsKeepsTheGivenOrder(t *testing.T) {
	items, _ := seedTranscode(t)
	for _, id := range []int64{1, 2, 3} {
		if err := items.Judge(t.Context(), []library.JudgedTranscodeItem{judge(id, "video", library.TranscodeNeeded)}); err != nil {
			t.Fatal(err)
		}
	}
	// Finished in the order 2, 3, 1 -- the reverse of neither id nor path order.
	for position, id := range []int64{2, 3, 1} {
		if err := items.Transition(t.Context(), id, library.TranscodeNeeded, library.TranscodeDone, nil); err != nil {
			t.Fatal(err)
		}
		if err := items.SetResult(t.Context(), id, library.TranscodeResult{FinishedAt: int64(100 + position)}); err != nil {
			t.Fatal(err)
		}
	}
	idsOf := func(listed []library.TranscodeListed) []int64 {
		var out []int64
		for _, one := range listed {
			out = append(out, one.Item.MediaObjectID)
		}
		return out
	}
	recent, err := items.Recent(t.Context(), 1, "video", 2)
	if err != nil || !reflect.DeepEqual(idsOf(recent), []int64{1, 3}) || recent[0].RelPath != "show b/e1.mkv" {
		t.Errorf("recent = %v, %v; want 1 then 3 with their paths", idsOf(recent), err)
	}
	if other, _ := items.Recent(t.Context(), 2, "", 5); len(other) != 0 {
		t.Errorf("another library's recent = %v, want none", idsOf(other))
	}
	byIDs, err := items.ListedByIDs(t.Context(), []int64{3, 99, 1})
	if err != nil || !reflect.DeepEqual(idsOf(byIDs), []int64{3, 1}) {
		t.Errorf("by ids = %v, %v; want 3 then 1, the unknown id left out", idsOf(byIDs), err)
	}
}

func TestTranscodeItems_FiguresSumTheFinishedFilesOfARangePerLibraryAndEngine(t *testing.T) {
	items, _ := seedTranscode(t)
	for _, id := range []int64{1, 2, 3} {
		if err := items.Judge(t.Context(), []library.JudgedTranscodeItem{judge(id, "video", library.TranscodeNeeded)}); err != nil {
			t.Fatal(err)
		}
		if err := items.Transition(t.Context(), id, library.TranscodeNeeded, library.TranscodeDone, nil); err != nil {
			t.Fatal(err)
		}
	}
	results := map[int64]library.TranscodeResult{
		1: {OriginalSizeBytes: 300, ResultSizeBytes: 100, EncodeSeconds: 10, Engine: "qsv", FinishedAt: 150},
		2: {OriginalSizeBytes: 100, ResultSizeBytes: 60, EncodeSeconds: 5, Engine: "qsv", FinishedAt: 160},
		3: {OriginalSizeBytes: 200, ResultSizeBytes: 90, EncodeSeconds: 8, Engine: "software", FinishedAt: 999},
	}
	for id, result := range results {
		if err := items.SetResult(t.Context(), id, result); err != nil {
			t.Fatal(err)
		}
	}
	got, err := items.Figures(t.Context(), 100, 200)
	want := []library.TranscodeFigure{{CategoryID: 1, Engine: "qsv", Files: 2, OriginalBytes: 400, ResultBytes: 160, EncodeSeconds: 15}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("figures = %+v, %v; want only the two qsv files inside the range: %+v", got, err, want)
	}
}

func TestTranscodeItems_ARecycledFileIsNeverAnalyzedPickedListedOrConvertedNow(t *testing.T) {
	items, opened := seedTranscode(t)
	for _, id := range []int64{1, 2, 3} {
		if err := items.Judge(t.Context(), []library.JudgedTranscodeItem{judge(id, "video", library.TranscodeNeeded)}); err != nil {
			t.Fatal(err)
		}
	}
	statements := []string{
		`INSERT INTO recycle_bin (id, original_path, recycled_path, reason, size_bytes, recycled_at, expires_at, media_object_id) VALUES (1, '/a', '/r/a', 'replaced', 1, 1, 99, 1), (2, '/b', '/r/b', 'replaced', 1, 1, 99, 3)`,
		`UPDATE recycle_bin SET restored_at = 5 WHERE id = 2`,
		`UPDATE library_path SET rel_path = 'recycle-bin/2026-12-04/9-e1.mkv' WHERE media_object_id = 2`,
		`INSERT INTO identification_queue (media_object_id, root_folder_id, rel_path, candidates_json, first_seen_at, last_seen_at) VALUES (4, 7, 'show c/e1.mkv', '[{"strategy":"screen"}]', 1, 1)`,
	}
	for _, statement := range statements {
		if _, err := opened.WriteDB().ExecContext(t.Context(), statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	analyze, _ := items.ObjectsToAnalyze(t.Context(), library.AnalyzeScope{CategoryID: 1, RootIDs: []int64{7}, TakesUnowned: true}, 10, 2, 0, 10)
	var ids []int64
	for _, one := range analyze {
		ids = append(ids, one.MediaObjectID)
	}
	if !reflect.DeepEqual(ids, []int64{3, 6}) {
		t.Errorf("analyze = %v; want 3 (its entry was restored) and 6 (4 is held by a screen; another target re-judges every file)", ids)
	}
	picks, err := items.Pick(t.Context(), library.OrderAlphabetical, 1, "video", 10)
	if err != nil || len(picks) != 1 || picks[0].MediaObjectID != 3 {
		t.Errorf("picks = %+v, %v; want only file 3", picks, err)
	}
	for _, id := range []int64{1, 2} {
		paths, _ := items.Paths(t.Context(), id)
		if len(paths) != 1 || !paths[0].Missing {
			t.Errorf("paths of %d = %+v; want one, marked missing", id, paths)
		}
	}
}

func TestTranscodeItems_AFileOfASharedRootIsJudgedForTheTypeWhoseWorkOwnsItAndAnUnownedOneForOneType(t *testing.T) {
	items, opened := seedTranscode(t)
	statements := []string{
		`INSERT INTO work (id, media_type, canonical_title, sort_title, added_at, updated_at) VALUES (1, 'tv', 'Series', 'series', 1, 1), (2, 'movie', 'Film', 'film', 1, 1)`,
		`INSERT INTO desired_item (work_id, category_id, profile_id, state) VALUES (1, 10, 1, 'COMPLETE'), (2, 11, 1, 'COMPLETE')`,
		`INSERT INTO work_file (work_id, media_object_id, first_seen_at) VALUES (1, 1, 1), (2, 2, 1)`,
	}
	for _, statement := range statements {
		if _, err := opened.WriteDB().ExecContext(t.Context(), statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	idsFor := func(scope library.AnalyzeScope) []int64 {
		page, err := items.ObjectsToAnalyze(t.Context(), scope, 9, 2, 0, 10)
		if err != nil {
			t.Fatal(err)
		}
		var ids []int64
		for _, one := range page {
			ids = append(ids, one.MediaObjectID)
		}
		return ids
	}
	series := library.AnalyzeScope{CategoryID: 10, RootIDs: []int64{7}, SiblingIDs: []int64{11}, TakesUnowned: true}
	films := library.AnalyzeScope{CategoryID: 11, RootIDs: []int64{7}, SiblingIDs: []int64{10}}
	if got := idsFor(series); !reflect.DeepEqual(got, []int64{1, 3, 4, 6}) {
		t.Errorf("series judge %v, want its episode file 1 and the unowned 3, 4, 6", got)
	}
	if got := idsFor(films); !reflect.DeepEqual(got, []int64{2}) {
		t.Errorf("films judge %v, want only its own file 2", got)
	}
}
