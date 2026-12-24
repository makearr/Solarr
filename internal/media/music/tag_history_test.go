package music_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"image"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/platform/artwork"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// shelfTagger reads a file as "audio|tags": what stands before the bar is its audio, which a tag write leaves alone.
type shelfTagger struct {
	mediatool.Tool
	fs    fsx.FS
	edits []mediatool.TagEdit
}

func (s *shelfTagger) AudioStreamMD5(_ context.Context, path string) (string, error) {
	file, err := s.fs.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = file.Close() }()
	content, err := io.ReadAll(file)
	audio, _, _ := strings.Cut(string(content), "|")
	return audio, err
}

func (s *shelfTagger) WriteTags(ctx context.Context, edits []mediatool.TagEdit) ([]mediatool.TagResult, error) {
	results := make([]mediatool.TagResult, len(edits))
	for i, edit := range edits {
		s.edits = append(s.edits, edit)
		results[i].Before, results[i].After = mediatool.Tags{}, mediatool.Tags{}
		for key, value := range edit.Fill {
			results[i].Changed = append(results[i].Changed, key)
			results[i].Before[key], results[i].After[key] = "", value
		}
		for key, change := range edit.Change {
			results[i].Changed = append(results[i].Changed, key)
			results[i].Before[key], results[i].After[key] = change.Expect, change.To
		}
		if edit.Cover != "" {
			results[i].Changed, results[i].CoverSHA = append(results[i].Changed, library.TagFieldCover), "abc"
		}
		audio, err := s.AudioStreamMD5(ctx, edit.Path)
		if err != nil {
			return nil, err
		}
		if err := fsx.WriteAtomic(s.fs, edit.Path, func(w io.Writer) error { _, err := io.WriteString(w, audio+"|tagged"); return err }); err != nil {
			return nil, err
		}
	}
	return results, nil
}

const shelved = "Heka/Zanuvode/01.m4a"

type shelf struct {
	*tagWritebackFixture
	tool *shelfTagger
}

// newShelf has one file written once, with its cover, and the writer set to send it again on the next run.
func newShelf(t *testing.T) shelf {
	t.Helper()
	fixture := newTagWritebackJob(t, music.TagRoot{ID: 1, Path: "/music", Options: music.TagOptions{FillEmpty: true, EmbedCover: true}})
	workID := identifyFile(t, fixture.opened, shelved, "rg-1", "rel-1")
	putFile(t, fixture.fs, logged, "first pressing")
	fetchedCover(t, fixture, workID)
	s := shelf{tagWritebackFixture: fixture, tool: &shelfTagger{fs: fixture.fs}}
	s.send(t)
	if len(s.tool.edits) != 1 || s.tool.edits[0].Cover == "" || len(writes(t, fixture)) != 2 {
		t.Fatalf("first write = %+v, log %+v; want the album and the cover", s.tool.edits, writes(t, fixture))
	}
	fixture.roots[0].Options.WriteIDs = true
	return s
}

func (s shelf) send(t *testing.T) {
	t.Helper()
	s.tool.edits = nil
	s.clock.Advance(time.Hour)
	if err := s.jobWith(s.tool).Run(t.Context(), jobs.Job{Type: music.TagWritebackJobType}); err != nil {
		t.Fatal(err)
	}
}

// found registers what a scan finds at a path now.
func (s shelf) found(t *testing.T, relPath, hash string) int64 {
	t.Helper()
	registered, err := library.NewPhysical(s.opened).RegisterBatch(t.Context(), 1, []library.PhysicalFile{
		{RelPath: relPath, SizeBytes: int64(len(hash)), QuickHash: hash, FirstSeenAt: firstSeen},
	})
	if err != nil {
		t.Fatal(err)
	}
	return registered[0].MediaObjectID
}

func (s shelf) undo(t *testing.T) []mediatool.TagEdit {
	t.Helper()
	s.tool.edits = nil
	payload, err := json.Marshal(music.TagRestorePayload{RunID: writeRunID(t, s), RootFolderID: 1})
	if err != nil {
		t.Fatal(err)
	}
	if err := (music.TagRestoreJob{Writer: s.jobWith(s.tool)}).Run(t.Context(), jobs.Job{Type: music.TagRestoreJobType, Payload: payload}); err != nil {
		t.Fatal(err)
	}
	return s.tool.edits
}

func writeRunID(t *testing.T, s shelf) string {
	t.Helper()
	runs, err := library.NewTagLog(s.opened).Runs(t.Context(), []int64{1}, 0, 10)
	if err != nil || len(runs) == 0 {
		t.Fatalf("runs = %+v %v", runs, err)
	}
	return runs[len(runs)-1].RunID
}

// Another file at the same path has no history: it gets its cover and its empty fields, and the old run cannot touch it.
func TestTagHistory_EndsWhereAnotherFileTakesThePlace(t *testing.T) {
	s := newShelf(t)
	putFile(t, s.fs, logged, "second pressing")
	s.found(t, shelved, "hash of the second")
	old := writeRunID(t, s)
	if edits := s.undo(t); len(edits) != 0 {
		t.Fatalf("undo wrote %+v to a file Solarr never wrote", edits)
	}
	log := library.NewTagLog(s.opened)
	rows, err := log.OfRun(t.Context(), old, 1, 0, 10)
	if err != nil || len(rows) != 2 || !rows[0].Replaced || !rows[1].Replaced || rows[0].UndoneAt != 0 {
		t.Fatalf("rows = %+v %v, want both marked replaced and not undone", rows, err)
	}
	s.send(t)
	if len(s.tool.edits) != 1 || s.tool.edits[0].Cover == "" || len(s.tool.edits[0].Wrote) != 0 || s.tool.edits[0].Fill["album"] == "" {
		t.Errorf("edits = %+v, want the new file filled and given its cover as one never written", s.tool.edits)
	}
}

// A file that is gone is reported as replaced, not as a failed write to try again for ever.
func TestTagHistory_AnUndoOfAGoneFileSaysSo(t *testing.T) {
	s := newShelf(t)
	if err := s.fs.Remove(logged); err != nil {
		t.Fatal(err)
	}
	s.undo(t)
	rows, err := library.NewTagLog(s.opened).OfRun(t.Context(), writeRunID(t, s), 1, 0, 10)
	if err != nil || len(rows) != 2 || !rows[0].Replaced {
		t.Errorf("rows = %+v %v, want them marked replaced", rows, err)
	}
}

// A renamed file keeps its history.
func TestTagHistory_FollowsARename(t *testing.T) {
	s := newShelf(t)
	const moved = "Heka/Zanuvode/1 - Zanu.m4a"
	files, err := library.NewTagLog(s.opened).OfRun(t.Context(), writeRunID(t, s), 1, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	renamePath(t, s, shelved, moved)
	s.send(t)
	if len(s.tool.edits) != 1 || s.tool.edits[0].Cover != "" || s.tool.edits[0].Wrote["album"] != files[0].After {
		t.Errorf("edits = %+v, want what was written carried along and no second cover", s.tool.edits)
	}
	if edits := s.undo(t); len(edits) != 1 || edits[0].Path != "/music/"+moved || edits[0].Uncover != "abc" {
		t.Errorf("undo = %+v, want the renamed file put back", edits)
	}
}

// A tagged copy split off a download is a new object; its history goes with it, through a later rename too.
func TestTagHistory_FollowsTheCopySplitOffADownload(t *testing.T) {
	s := newShelf(t)
	before, err := library.NewTagLog(s.opened).OfRun(t.Context(), writeRunID(t, s), 1, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	// The download still holds the object the path had, so the scan gives the tagged copy one of its own.
	download := addPath(t, s, before[0].MediaObjectID, "download/01.m4a")
	object := s.found(t, shelved, "hash of the tagged copy")
	if object == before[0].MediaObjectID {
		t.Fatalf("object %d kept, want the copy split off (download path %d)", object, download)
	}
	after, err := library.NewTagLog(s.opened).OfRun(t.Context(), writeRunID(t, s), 1, 0, 10)
	if err != nil || len(after) != 2 || after[0].MediaObjectID != object || after[1].MediaObjectID != object {
		t.Fatalf("log = %+v %v, want it on object %d", after, err, object)
	}
	log := library.NewTagLog(s.opened)
	history, err := log.History(t.Context(), library.TaggedFile{MediaObjectID: object, RootFolderID: 1, RelPath: "renamed since.m4a"})
	if err != nil {
		t.Fatal(err)
	}
	wrote, covered := history.Wrote(object, "first pressing")
	if want := (map[string]string{"album": before[0].After}); !covered || !reflect.DeepEqual(wrote, want) {
		t.Errorf("wrote = %v %v, want %v and the cover", wrote, covered, want)
	}
	if other, covered := history.Wrote(object, "second pressing"); covered || other != nil {
		t.Errorf("other audio = %v %v, want no history", other, covered)
	}
}

func fetchedCover(t *testing.T, fixture *tagWritebackFixture, workID int64) {
	t.Helper()
	encoded, err := artwork.EncodeWebP(image.NewRGBA(image.Rect(0, 0, 8, 8)))
	if err != nil {
		t.Fatal(err)
	}
	if err := fixture.fs.MkdirAll("/cache/images", 0o755); err != nil {
		t.Fatal(err)
	}
	putFile(t, fixture.fs, "/cache/images/work-1-cover-full.webp", string(encoded))
	if err := library.NewArtworks(fixture.opened).Record(t.Context(), workID, "", "work-1-cover", 8, 8, 5); err != nil {
		t.Fatal(err)
	}
}

func exec(t *testing.T, s shelf, query string, args ...any) int64 {
	t.Helper()
	var id int64
	if err := s.opened.Write(t.Context(), store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, query, args...)
		if err != nil {
			return err
		}
		id, err = result.LastInsertId()
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return id
}

// renamePath moves the file as Solarr's own rename does: the same object under another path.
func renamePath(t *testing.T, s shelf, from, to string) {
	t.Helper()
	if err := s.fs.Rename("/music/"+from, "/music/"+to); err != nil {
		t.Fatal(err)
	}
	exec(t, s, "UPDATE library_path SET rel_path = ? WHERE rel_path = ?", to, from)
}

// addPath gives an object a second path, as a download's hard link does.
func addPath(t *testing.T, s shelf, object int64, relPath string) int64 {
	t.Helper()
	return exec(t, s, "INSERT INTO library_path (media_object_id, root_folder_id, rel_path, link_kind, is_primary, created_at, last_seen_at) VALUES (?, 2, ?, 'hardlink', 0, 1, 1)", object, relPath)
}

// Without a hash only the same object counts, never the path alone.
func TestSameTaggedFile(t *testing.T) {
	for _, one := range []struct {
		logged, audio string
		object, now   int64
		want          bool
	}{
		{"a", "a", 1, 2, true}, {"a", "b", 1, 1, false}, {"", "b", 1, 1, true},
		{"", "b", 1, 2, false}, {"a", "", 1, 1, true}, {"a", "", 1, 0, false},
	} {
		if got := library.SameTaggedFile(one.object, one.logged, one.now, one.audio); got != one.want {
			t.Errorf("SameTaggedFile(%d, %q, %d, %q) = %v", one.object, one.logged, one.now, one.audio, got)
		}
	}
}

// Another choice of files is another request: the second must not be swallowed by the one still waiting.
func TestTagRequests_AreOneJobOnlyForTheSameFiles(t *testing.T) {
	queue := newSearchQueue(t)
	restore := func(files ...int64) string {
		return music.TagRestoreActionKey(music.TagRestorePayload{RunID: "run", RootFolderID: 1, Files: files})
	}
	if restore(1) == restore(2) || restore() == restore(1) || restore(1, 2) != restore(2, 1) {
		t.Errorf("restore keys = %q %q %q", restore(), restore(1), restore(2))
	}
	retag := func(object int64, token string) {
		if err := music.EnqueueTagRetag(t.Context(), queue, music.TagRetagPayload{WorkID: 1, ReleaseMBID: "rel-2",
			Files: []music.RetagChoice{{MediaObjectID: object, RootFolderID: 1, Token: token}}}); err != nil {
			t.Fatal(err)
		}
	}
	for _, files := range [][]int64{{1}, {2}, {1}} {
		if err := music.EnqueueTagRestore(t.Context(), queue, music.TagRestorePayload{RunID: "run", RootFolderID: 1, Files: files}); err != nil {
			t.Fatal(err)
		}
	}
	retag(1, "a")
	retag(2, "a")
	retag(2, "b")
	retag(1, "a")
	counts, err := queue.Counts(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	// Two choices of files to restore; three of files and tokens to retag.
	if got := counts[jobs.StatePending][jobs.PoolFiles]; got != 5 {
		t.Errorf("queued = %d jobs, want 5 (%v)", got, counts)
	}
}

// Taking back a write that never landed leaves the run's time and kind.
func TestTagLog_ForgetKeepsTheRunsTime(t *testing.T) {
	opened, _, _ := newTestLibrary(t)
	log := library.NewTagLog(opened)
	file := func(object int64) library.TaggedFile {
		return library.TaggedFile{MediaObjectID: object, RootFolderID: 1, RelPath: "a.flac"}
	}
	for _, object := range []int64{1, 2} {
		if err := log.Add(t.Context(), "run", library.TagRunRetag, file(object), "", []library.TagFieldChange{{Field: "album", After: "New"}}, 5000); err != nil {
			t.Fatal(err)
		}
	}
	if err := log.Forget(t.Context(), "run", file(2)); err != nil {
		t.Fatal(err)
	}
	runs, err := log.Runs(t.Context(), []int64{1}, 0, 10)
	if err != nil || len(runs) != 1 || runs[0].At != 5000 || runs[0].Files != 1 || runs[0].Fields != 1 || runs[0].Kind != library.TagRunRetag {
		t.Errorf("runs = %+v %v", runs, err)
	}
}
