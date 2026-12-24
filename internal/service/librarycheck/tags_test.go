package librarycheck_test

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/identify/findings"
	"github.com/makearr/Solarr/internal/service/librarycheck"
)

type tagger struct {
	reason   string
	filled   []string
	restored []string
}

func (f *tagger) Fill(_ context.Context, runID string, _, _ int64) (string, error) {
	f.filled = append(f.filled, runID)
	return f.reason, nil
}

func (f *tagger) Restore(_ context.Context, runID string, _, _ int64) (bool, error) {
	f.restored = append(f.restored, runID)
	return true, nil
}

func (f *fixture) sql(t *testing.T, statement string, args ...any) {
	t.Helper()
	err := f.store.Write(t.Context(), store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, statement, args...)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) open(t *testing.T, check findings.Key) []library.Finding {
	t.Helper()
	found, err := f.engine.Findings.List(t.Context(), library.FindingFilter{State: findings.Open, Checks: []findings.Key{check}, RootFolderIDs: []int64{rootID}}, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func (f *fixture) fix(t *testing.T, check findings.Key) librarycheck.Outcome {
	t.Helper()
	outcome, err := f.engine.Fix(t.Context(), "batch", librarycheck.Selection{Checks: []findings.Key{check}, Roots: []int64{rootID}}, func(int) {})
	if err != nil {
		t.Fatal(err)
	}
	return outcome
}

// An empty tag is filled by the writer under the finding's batch, taken back by its undo, and stays open when nothing
// was written.
func TestFix_EmptyTagsAreFilledAndUndone(t *testing.T) {
	f := newFixture(t)
	writer := &tagger{reason: librarycheck.KeptNothing}
	f.engine.Tagger, f.engine.FillsTags = writer, func(int64) bool { return false }
	f.sql(t, "INSERT INTO tag_facts (media_object_id, album_key, album_artist_key, missing, release_group_mbid) VALUES (?, '', '', 'album', '')", f.object)
	f.evaluate(t)
	if len(f.open(t, findings.TagsEmpty)) != 1 {
		t.Fatal("want the empty tag found")
	}
	if outcome := f.fix(t, findings.TagsEmpty); outcome.Done != 0 || outcome.Kept[librarycheck.KeptNothing] != 1 || len(f.open(t, findings.TagsEmpty)) != 1 {
		t.Fatalf("outcome = %+v, want it kept and still open", outcome)
	}
	writer.reason = ""
	if outcome := f.fix(t, findings.TagsEmpty); outcome.Done != 1 || len(f.open(t, findings.TagsEmpty)) != 0 {
		t.Fatalf("outcome = %+v, want it done", outcome)
	}
	outcome, err := f.engine.Undo(t.Context(), "batch", 0)
	if err != nil || outcome.Done != 1 || len(writer.restored) != 1 || writer.restored[0] != "batch" || !f.exists() {
		t.Fatalf("undo = %+v (%v), restored %v", outcome, err, writer.restored)
	}

	f.root.ReadOnly = true
	f.sql(t, "DELETE FROM finding")
	f.evaluate(t)
	if outcome := f.fix(t, findings.TagsEmpty); outcome.Kept[librarycheck.KeptReadOnly] != 1 || len(writer.filled) != 2 {
		t.Fatalf("outcome = %+v, filled %v; want a read-only root left alone", outcome, writer.filled)
	}
}

// An album with no cover is refreshed once, and not when it has one by the time of the fix.
func TestFix_AnAlbumWithoutACoverIsAskedForAgain(t *testing.T) {
	f := newFixture(t)
	var refreshed []int64
	f.engine.Refresh = func(_ context.Context, workID int64) error {
		refreshed = append(refreshed, workID)
		return nil
	}
	f.sql(t, "UPDATE media_object SET kind = 'audio' WHERE id = ?", f.object)
	f.sql(t, "INSERT INTO work (id, media_type, canonical_title, sort_title, year, added_at, updated_at) VALUES (7, 'music', 'Heka', 'heka', 2001, 0, 0)")
	f.sql(t, "INSERT INTO work_file (work_id, media_object_id, first_seen_at) VALUES (7, ?, 0)", f.object)
	f.evaluate(t)
	if found := f.open(t, findings.CoverMissing); len(found) != 1 || found[0].Label != "Heka" {
		t.Fatalf("findings = %+v, want the album", found)
	}
	f.sql(t, "INSERT INTO artwork (subject_type, subject_id, kind, cache_key) VALUES ('work', 7, 'cover', 'k')")
	if outcome := f.fix(t, findings.CoverMissing); outcome.Kept[librarycheck.KeptPasses] != 1 || len(refreshed) != 0 {
		t.Fatalf("outcome = %+v, want nothing asked for an album that has its cover now", outcome)
	}
	f.sql(t, "DELETE FROM artwork")
	f.sql(t, "DELETE FROM finding")
	f.evaluate(t)
	ask := func(selection librarycheck.Selection) librarycheck.Outcome {
		t.Helper()
		outcome, err := f.engine.Fix(t.Context(), "batch", selection, func(int) {})
		if err != nil {
			t.Fatal(err)
		}
		return outcome
	}
	both := librarycheck.Selection{Checks: []findings.Key{findings.CoverMissing, findings.MetadataGaps}, Roots: []int64{rootID}}
	if len(f.open(t, findings.MetadataGaps)) != 1 {
		t.Fatal("want the album's gaps found too")
	}
	// One album with two such findings is asked once, and neither is fixed by asking.
	if outcome := ask(both); outcome.Asked != 1 || outcome.Done != 0 || len(outcome.Kept) != 0 || len(refreshed) != 1 || refreshed[0] != 7 {
		t.Fatalf("outcome = %+v, refreshed %v", outcome, refreshed)
	}
	open := f.open(t, findings.CoverMissing)
	if len(open) != 1 || open[0].AskedAt != f.clock.Now().Unix() {
		t.Fatalf("findings = %+v, want it open and saying when it was asked", open)
	}
	f.clock.Advance(29 * 24 * time.Hour)
	if outcome := ask(both); outcome.Asked != 0 || outcome.Kept[librarycheck.KeptAsked] != 2 || len(refreshed) != 1 {
		t.Fatalf("a bulk run within 30 days = %+v, refreshed %v", outcome, refreshed)
	}
	if outcome := ask(librarycheck.Selection{IDs: []int64{open[0].ID}}); outcome.Asked != 1 || len(refreshed) != 2 {
		t.Fatalf("by hand = %+v, refreshed %v", outcome, refreshed)
	}
	f.clock.Advance(31 * 24 * time.Hour)
	if outcome := ask(both); outcome.Asked != 1 || len(refreshed) != 3 {
		t.Fatalf("a bulk run after 30 days = %+v, refreshed %v", outcome, refreshed)
	}
	f.sql(t, "INSERT INTO artwork (subject_type, subject_id, kind, cache_key) VALUES ('work', 7, 'cover', 'k')")
	f.evaluate(t)
	if left := f.open(t, findings.CoverMissing); len(left) != 0 {
		t.Errorf("open = %+v, want it closed once the check passes", left)
	}
}

// A block a cut-off run left behind is the next fix's: taken over when the file still fails, lifted when it passes.
func TestFix_TakesOverOrLiftsTheBlockACutOffRunLeft(t *testing.T) {
	for _, passes := range []bool{false, true} {
		f := newFixture(t)
		if _, err := f.engine.Blocks.Create(t.Context(), library.NewBlock{
			QuickHash: "quick", SizeBytes: 5, Reason: library.BlockReasonCorrupt, Note: string(findings.AudioTruncated),
			Source: library.BlockSourceUser, CreatedAt: f.clock.Now().Unix(),
		}); err != nil {
			t.Fatal(err)
		}
		if passes {
			f.meter.seconds = 200
		}
		f.fixSafe(t)
		blocks, err := f.engine.Blocks.List(t.Context(), 0, 10)
		if err != nil {
			t.Fatal(err)
		}
		if passes {
			if len(blocks) != 0 {
				t.Errorf("a file that passes keeps %d blocks", len(blocks))
			}
			continue
		}
		if len(blocks) != 1 {
			t.Fatalf("blocks = %+v, want the earlier one only", blocks)
		}
		if _, err := f.engine.Undo(t.Context(), "batch", 0); err != nil {
			t.Fatal(err)
		}
		if blocks, err = f.engine.Blocks.List(t.Context(), 0, 10); err != nil || len(blocks) != 0 {
			t.Errorf("after undo blocks = %+v (%v), want none", blocks, err)
		}
	}
}

// A tag edit that keeps the size is seen by its time; either way the tags are read again.
func TestScan_AFileEditedOutsideHasItsTagsReadAgain(t *testing.T) {
	f := newFixture(t)
	physical := library.NewPhysical(f.store)
	read := func() (rows int) {
		t.Helper()
		if err := f.store.Read().QueryRowContext(t.Context(), "SELECT COUNT(*) FROM tag_facts WHERE media_object_id = ?", f.object).Scan(&rows); err != nil {
			t.Fatal(err)
		}
		return rows
	}
	seen := func(mtime int64) {
		t.Helper()
		if err := physical.RecordMtimes(t.Context(), rootID, []library.PathStamp{{RelPath: relPath, SizeBytes: 5, MtimeNs: mtime}}); err != nil {
			t.Fatal(err)
		}
	}
	store := func() {
		t.Helper()
		f.sql(t, "INSERT OR REPLACE INTO tag_facts (media_object_id, album_key, album_artist_key, missing, release_group_mbid) VALUES (?, 'a', 'b', 'album', '')", f.object)
	}
	seen(100)
	store()
	seen(100)
	if read() != 1 {
		t.Fatal("an untouched file's tags were dropped")
	}
	seen(200)
	if read() != 0 {
		t.Error("tags kept after an edit of the same size")
	}
	store()
	if _, err := physical.RegisterBatch(t.Context(), rootID, []library.PhysicalFile{{RelPath: relPath, SizeBytes: 9, QuickHash: "other", FirstSeenAt: f.clock.Now()}}); err != nil {
		t.Fatal(err)
	}
	if read() != 0 {
		t.Error("tags kept after the content changed")
	}
}
