package moverjob_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/storetest"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/moving/mover"
	"github.com/makearr/Solarr/internal/moving/moverjob"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/migrations"
)

// fakeRoots is a fixed, in-memory root-folder table -- the same "caller
// supplies pre-fetched facts" shape mover.Plan's own Request.Roots uses.
type fakeRoots map[int64]moverjob.RootFolder

func (r fakeRoots) RootFolder(id int64) (moverjob.RootFolder, bool) {
	root, ok := r[id]
	return root, ok
}

type fixture struct {
	fsys  fsx.FS
	store *store.Store
	clock *clock.Fake
	// finished counts the jobs whose files all moved.
	finished int
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	directory := t.TempDir()
	backups := filepath.Join(directory, "backups")
	if err := os.MkdirAll(backups, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}

	fake := clock.NewFakeAtEpoch()
	memory := fsx.NewMem(fake)

	opened, err := storetest.Open(t, fake, store.Config{
		Name: "library", Path: filepath.Join(directory, "library.db"),
		Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = opened.Close() })
	owner, err := migrations.Library()
	if err != nil {
		t.Fatalf("migrations: %v", err)
	}
	if err := store.Migrate(t.Context(), opened, backups, owner); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	return &fixture{fsys: memory, store: opened, clock: fake}
}

func (f *fixture) writeFile(t *testing.T, absolute string, contents string) {
	t.Helper()
	if err := f.fsys.MkdirAll(filepath.Dir(absolute), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	file, err := f.fsys.Create(absolute)
	if err != nil {
		t.Fatalf("Create(%q): %v", absolute, err)
	}
	if _, err := file.Write([]byte(contents)); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if err := file.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func (f *fixture) readFile(t *testing.T, absolute string) string {
	t.Helper()
	file, err := f.fsys.Open(absolute)
	if err != nil {
		t.Fatalf("Open(%q): %v", absolute, err)
	}
	defer func() { _ = file.Close() }()
	data := make([]byte, 4096)
	n, _ := file.Read(data)
	return string(data[:n])
}

func (f *fixture) exists(absolute string) bool {
	_, err := f.fsys.Stat(absolute)
	return err == nil
}

// registerObject creates one media_object with a library_path at
// rootFolderID/relPath, returning its id.
func (f *fixture) registerObject(t *testing.T, rootFolderID int64, relPath, contents string) int64 {
	t.Helper()
	physical := library.NewPhysical(f.store)
	ids, err := physical.RegisterBatch(t.Context(), rootFolderID, []library.PhysicalFile{{
		RelPath: relPath, SizeBytes: int64(len(contents)),
		QuickHash: relPath, FirstSeenAt: f.clock.Now(),
	}})
	if err != nil {
		t.Fatalf("RegisterBatch: %v", err)
	}
	return ids[0].MediaObjectID
}

// moveOne records a job that moves the nine-byte object on root 1 to destination on the same root.
func (f *fixture) moveOne(t *testing.T, objectID int64, destination string) int64 {
	t.Helper()
	jobID, err := moverjob.Record(t.Context(), library.NewMoveJobs(f.store), library.NewMoveJob{
		Reason: string(mover.ReasonMove), CreatedAt: f.clock.Now().Unix(),
	}, mover.MovePlan{Moves: []mover.PlannedMove{{MediaObjectID: objectID, DestRootFolderID: 1, DestRelPath: destination, SizeBytes: 9}}}, false)
	if err != nil {
		t.Fatalf("Record: %v", err)
	}
	return jobID
}

func (f *fixture) job(roots moverjob.RootFolders) *moverjob.Job {
	return moverjob.NewJob(moverjob.Config{
		FS: f.fsys, MoveJobs: library.NewMoveJobs(f.store), Physical: library.NewPhysical(f.store), Links: library.NewObjectLinks(f.store),
		Roots: roots, Clock: f.clock, Logger: slog.New(slog.DiscardHandler),
		Finished: func(context.Context, int64) { f.finished++ },
	})
}

func (f *fixture) jobWithDrainCompletion(roots moverjob.RootFolders, completion moverjob.DrainCompletion) *moverjob.Job {
	return moverjob.NewJob(moverjob.Config{
		FS: f.fsys, MoveJobs: library.NewMoveJobs(f.store), Physical: library.NewPhysical(f.store), Links: library.NewObjectLinks(f.store),
		Roots: roots, DrainCompletion: completion, Clock: f.clock, Logger: slog.New(slog.DiscardHandler),
	})
}

// fakeDrainCompletion records whether and how it was called, without
// needing a real settings-backed Roots/Files pair -- moverjob only cares
// that the hook fires for the right job, not what it does.
type fakeDrainCompletion struct {
	calls            int
	lastRootFolderID int64
	lastMoveJobID    int64
}

func (f *fakeDrainCompletion) CompleteDrainIfEmpty(_ context.Context, rootFolderID, moveJobID int64) error {
	f.calls++
	f.lastRootFolderID, f.lastMoveJobID = rootFolderID, moveJobID
	return nil
}

func (f *fixture) run(t *testing.T, job *moverjob.Job, moveJobID int64) error {
	t.Helper()
	data, err := json.Marshal(moverjob.Payload{MoveJobID: moveJobID})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	return job.Run(t.Context(), jobs.Job{Type: moverjob.JobType, Payload: data})
}

// TestJob_MovesAFileCrossFilesystemAndRecordsIt exercises the copy/verify
// path (ADR-51's own COPY/VERIFY/RECORD/UNLINK, Invariant 77): different
// FSIDs, so ApplyOne copies rather than renaming.
func TestJob_MovesAFileCrossFilesystemAndRecordsIt(t *testing.T) {
	fx := newFixture(t)
	fx.writeFile(t, "/root1/Artist/Album/track.flac", "the bytes")
	objectID := fx.registerObject(t, 1, "Artist/Album/track.flac", "the bytes")

	moveJobs := library.NewMoveJobs(fx.store)
	jobID, err := moveJobs.Create(t.Context(), library.NewMoveJob{
		Reason: string(mover.ReasonCategory), FilesTotal: 1, BytesTotal: 9,
		PlanJSON: "{}", CreatedAt: fx.clock.Now().Unix(),
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := moveJobs.AddItems(t.Context(), jobID, []library.NewMoveItem{{
		MediaObjectID: objectID, AffinityKey: "artist:1", DestRootID: 2,
		DestRelPath: "Artist/Album/track.flac", Bytes: 9,
	}}); err != nil {
		t.Fatalf("AddItems: %v", err)
	}

	roots := fakeRoots{1: {Path: "/root1", FSID: "fs-a"}, 2: {Path: "/root2", FSID: "fs-b"}}
	if err := fx.run(t, fx.job(roots), jobID); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if got := fx.readFile(t, "/root2/Artist/Album/track.flac"); got != "the bytes" {
		t.Errorf("dest content = %q, want %q", got, "the bytes")
	}
	if fx.exists("/root1/Artist/Album/track.flac") {
		t.Error("source file still exists after a completed move")
	}
	if fx.finished != 1 {
		t.Errorf("finished hook ran %d times, want once for the libraries' counts", fx.finished)
	}

	physical := library.NewPhysical(fx.store)
	paths, err := physical.PathsForObject(t.Context(), objectID)
	if err != nil {
		t.Fatalf("PathsForObject: %v", err)
	}
	if len(paths) != 1 || paths[0].RootFolderID != 2 || paths[0].RelPath != "Artist/Album/track.flac" {
		t.Fatalf("paths = %+v, want the one path moved to root 2", paths)
	}
	if paths[0].MediaObjectID != objectID {
		t.Error("media_object_id changed across a relocation -- Invariant 70 violated")
	}

	job, err := moveJobs.Get(t.Context(), jobID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if job.State != library.MoveJobDone || job.FilesDone != 1 || job.BytesDone != 9 {
		t.Errorf("job = %+v, want DONE/1/9", job)
	}
	items, err := moveJobs.ListItems(t.Context(), jobID)
	if err != nil {
		t.Fatalf("ListItems: %v", err)
	}
	if len(items) != 1 || items[0].State != library.MoveItemDone {
		t.Fatalf("items = %+v, want one DONE item", items)
	}
}

// TestJob_MovesAFileSameFilesystemViaRename exercises the rename(2) path:
// both roots share an FSID, so ApplyOne renames atomically instead of
// copying.
func TestJob_MovesAFileSameFilesystemViaRename(t *testing.T) {
	fx := newFixture(t)
	fx.writeFile(t, "/root1/Old/track.flac", "same-fs bytes")
	objectID := fx.registerObject(t, 1, "Old/track.flac", "same-fs bytes")

	moveJobs := library.NewMoveJobs(fx.store)
	jobID, err := moveJobs.Create(t.Context(), library.NewMoveJob{
		Reason: string(mover.ReasonRename), FilesTotal: 1, BytesTotal: 13,
		PlanJSON: "{}", CreatedAt: fx.clock.Now().Unix(),
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := moveJobs.AddItems(t.Context(), jobID, []library.NewMoveItem{{
		MediaObjectID: objectID, DestRootID: 1, DestRelPath: "New/track.flac", Bytes: 13,
	}}); err != nil {
		t.Fatalf("AddItems: %v", err)
	}

	roots := fakeRoots{1: {Path: "/root1", FSID: "fs-a"}}
	if err := fx.run(t, fx.job(roots), jobID); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if !fx.exists("/root1/New/track.flac") {
		t.Error("renamed file missing at its new path")
	}
	if fx.exists("/root1/Old/track.flac") {
		t.Error("source file still exists after a same-filesystem rename")
	}
	if fx.exists("/root1/Old") {
		t.Error("now-empty source directory was not tidied away")
	}
}

// TestJob_SkipsRelocationWhenTheItemIsAlreadyAtItsDestination covers the
// resume case where a prior attempt completed RECORD (library_path already
// points at the destination) but crashed before the item was marked DONE --
// move_item does not persist the old source location, so the job cannot
// unlink it again; it can only finish the bookkeeping.
func TestJob_SkipsRelocationWhenTheItemIsAlreadyAtItsDestination(t *testing.T) {
	fx := newFixture(t)
	objectID := fx.registerObject(t, 2, "Artist/Album/track.flac", "already moved")

	moveJobs := library.NewMoveJobs(fx.store)
	jobID, err := moveJobs.Create(t.Context(), library.NewMoveJob{
		Reason: string(mover.ReasonCategory), FilesTotal: 1, BytesTotal: 13,
		PlanJSON: "{}", CreatedAt: fx.clock.Now().Unix(),
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := moveJobs.AddItems(t.Context(), jobID, []library.NewMoveItem{{
		MediaObjectID: objectID, DestRootID: 2, DestRelPath: "Artist/Album/track.flac", Bytes: 13,
	}}); err != nil {
		t.Fatalf("AddItems: %v", err)
	}

	// Deliberately no source file on disk and no root 1 in fakeRoots -- if
	// the job tried to treat this as a fresh move it would fail looking up
	// a source root, proving the already-there branch is what actually ran.
	roots := fakeRoots{2: {Path: "/root2", FSID: "fs-b"}}
	if err := fx.run(t, fx.job(roots), jobID); err != nil {
		t.Fatalf("Run: %v", err)
	}

	items, err := moveJobs.ListItems(t.Context(), jobID)
	if err != nil {
		t.Fatalf("ListItems: %v", err)
	}
	if len(items) != 1 || items[0].State != library.MoveItemDone {
		t.Fatalf("items = %+v, want one DONE item", items)
	}
}

// TestJob_OneItemFailureDoesNotStopTheJob matches import.inspect's own
// "one bad unit does not fail the batch" reasoning: a move to an unknown
// root fails that one item without preventing the other from completing.
func TestJob_OneItemFailureDoesNotStopTheJob(t *testing.T) {
	fx := newFixture(t)
	fx.writeFile(t, "/root1/ok.flac", "fine")
	okID := fx.registerObject(t, 1, "ok.flac", "fine")
	fx.writeFile(t, "/root1/broken.flac", "boom")
	brokenID := fx.registerObject(t, 1, "broken.flac", "boom")

	moveJobs := library.NewMoveJobs(fx.store)
	jobID, err := moveJobs.Create(t.Context(), library.NewMoveJob{
		Reason: string(mover.ReasonRebalance), FilesTotal: 2, BytesTotal: 8,
		PlanJSON: "{}", CreatedAt: fx.clock.Now().Unix(),
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := moveJobs.AddItems(t.Context(), jobID, []library.NewMoveItem{
		{MediaObjectID: okID, DestRootID: 2, DestRelPath: "ok.flac", Bytes: 4},
		{MediaObjectID: brokenID, DestRootID: 99, DestRelPath: "broken.flac", Bytes: 4},
	}); err != nil {
		t.Fatalf("AddItems: %v", err)
	}

	roots := fakeRoots{1: {Path: "/root1", FSID: "fs-a"}, 2: {Path: "/root2", FSID: "fs-b"}}
	if err := fx.run(t, fx.job(roots), jobID); err != nil {
		t.Fatalf("Run: %v", err)
	}

	items, err := moveJobs.ListItems(t.Context(), jobID)
	if err != nil {
		t.Fatalf("ListItems: %v", err)
	}
	states := map[int64]string{}
	for _, item := range items {
		states[item.MediaObjectID] = item.State
	}
	if states[okID] != library.MoveItemDone {
		t.Errorf("ok item state = %q, want DONE", states[okID])
	}
	if states[brokenID] != library.MoveItemFailed {
		t.Errorf("broken item state = %q, want FAILED", states[brokenID])
	}

	job, err := moveJobs.Get(t.Context(), jobID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if job.State != library.MoveJobDone {
		t.Errorf("job.State = %q, want DONE even with one failed item", job.State)
	}
}

func TestJob_AJobThatMovedNoFileFailsAndTellsTheUndoHook(t *testing.T) {
	fx := newFixture(t)
	fx.writeFile(t, "/root1/broken.flac", "boom")
	brokenID := fx.registerObject(t, 1, "broken.flac", "boom")
	moveJobs := library.NewMoveJobs(fx.store)
	jobID, err := moveJobs.Create(t.Context(), library.NewMoveJob{
		Reason: string(mover.ReasonCategory), FilesTotal: 1, BytesTotal: 4, PlanJSON: "{}", CreatedAt: fx.clock.Now().Unix(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := moveJobs.AddItems(t.Context(), jobID, []library.NewMoveItem{{MediaObjectID: brokenID, DestRootID: 99, DestRelPath: "broken.flac", Bytes: 4}}); err != nil {
		t.Fatal(err)
	}
	var undone []int64
	job := moverjob.NewJob(moverjob.Config{
		FS: fx.fsys, MoveJobs: moveJobs, Physical: library.NewPhysical(fx.store), Links: library.NewObjectLinks(fx.store),
		Roots: fakeRoots{1: {Path: "/root1", FSID: "fs-a"}}, Clock: fx.clock, Logger: slog.New(slog.DiscardHandler),
		Failed:   func(_ context.Context, id int64) { undone = append(undone, id) },
		Finished: func(context.Context, int64) { fx.finished++ },
	})
	if err := fx.run(t, job, jobID); err != nil {
		t.Fatalf("Run: %v", err)
	}
	got, err := moveJobs.Get(t.Context(), jobID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != library.MoveJobFailed || got.Error == "" {
		t.Errorf("job = %+v, want FAILED with the first failure's text", got)
	}
	if len(undone) != 1 || undone[0] != jobID || fx.finished != 0 {
		t.Errorf("undo hook ran for %v, finished hook %d times; want the undo once for job %d and no finish", undone, fx.finished, jobID)
	}
}

// TestJob_TidyStopsAtANonEmptyDirectory proves TIDY does not reach past a
// sibling file still using the parent directory.
func TestJob_TidyStopsAtANonEmptyDirectory(t *testing.T) {
	fx := newFixture(t)
	fx.writeFile(t, "/root1/Artist/Album1/track.flac", "one")
	fx.writeFile(t, "/root1/Artist/Album2/other.flac", "two")
	objectID := fx.registerObject(t, 1, "Artist/Album1/track.flac", "one")

	moveJobs := library.NewMoveJobs(fx.store)
	jobID, err := moveJobs.Create(t.Context(), library.NewMoveJob{
		Reason: string(mover.ReasonCategory), FilesTotal: 1, BytesTotal: 3,
		PlanJSON: "{}", CreatedAt: fx.clock.Now().Unix(),
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := moveJobs.AddItems(t.Context(), jobID, []library.NewMoveItem{{
		MediaObjectID: objectID, DestRootID: 2, DestRelPath: "Artist/Album1/track.flac", Bytes: 3,
	}}); err != nil {
		t.Fatalf("AddItems: %v", err)
	}

	roots := fakeRoots{1: {Path: "/root1", FSID: "fs-a"}, 2: {Path: "/root2", FSID: "fs-b"}}
	if err := fx.run(t, fx.job(roots), jobID); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if fx.exists("/root1/Artist/Album1") {
		t.Error("now-empty Album1 directory was not tidied away")
	}
	if !fx.exists("/root1/Artist") {
		t.Error("Artist directory was removed despite Album2 still using it")
	}
	if !fx.exists("/root1/Artist/Album2/other.flac") {
		t.Error("sibling file was disturbed by TIDY")
	}
}

// TestJob_TidyNeverRemovesTheRootFolderItself covers the one case where the
// source root becomes genuinely empty after a move: TIDY must stop at the
// root's own directory, never remove it -- deleting a root folder's own
// directory entry out from under settings.db would break every future
// operation against it, distinct from the "stopped by a non-empty sibling"
// case TestJob_TidyStopsAtANonEmptyDirectory already covers.
func TestJob_TidyNeverRemovesTheRootFolderItself(t *testing.T) {
	fx := newFixture(t)
	fx.writeFile(t, "/root1/OnlyAlbum/track.flac", "only file")
	objectID := fx.registerObject(t, 1, "OnlyAlbum/track.flac", "only file")

	moveJobs := library.NewMoveJobs(fx.store)
	jobID, err := moveJobs.Create(t.Context(), library.NewMoveJob{
		Reason: string(mover.ReasonCategory), FilesTotal: 1, BytesTotal: 9,
		PlanJSON: "{}", CreatedAt: fx.clock.Now().Unix(),
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := moveJobs.AddItems(t.Context(), jobID, []library.NewMoveItem{{
		MediaObjectID: objectID, DestRootID: 2, DestRelPath: "OnlyAlbum/track.flac", Bytes: 9,
	}}); err != nil {
		t.Fatalf("AddItems: %v", err)
	}

	roots := fakeRoots{1: {Path: "/root1", FSID: "fs-a"}, 2: {Path: "/root2", FSID: "fs-b"}}
	if err := fx.run(t, fx.job(roots), jobID); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if !fx.exists("/root1") {
		t.Error("TIDY removed the root folder's own directory, not just its now-empty contents")
	}
}

// TestJob_CallsDrainCompletionForADrainJobWithASourceRoot proves the
// completion hook fires with the right (source root, move job) pair once a
// DRAIN job finishes -- the real gap a live container run found: nothing
// ever checked back to advance drain_state once the move itself succeeded.
func TestJob_CallsDrainCompletionForADrainJobWithASourceRoot(t *testing.T) {
	fx := newFixture(t)
	fx.writeFile(t, "/root1/track.flac", "bytes")
	objectID := fx.registerObject(t, 1, "track.flac", "bytes")

	moveJobs := library.NewMoveJobs(fx.store)
	sourceRootID := int64(1)
	jobID, err := moveJobs.Create(t.Context(), library.NewMoveJob{
		Reason: string(mover.ReasonDrain), SourceRootID: &sourceRootID, FilesTotal: 1, BytesTotal: 5,
		PlanJSON: "{}", CreatedAt: fx.clock.Now().Unix(),
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := moveJobs.AddItems(t.Context(), jobID, []library.NewMoveItem{{
		MediaObjectID: objectID, DestRootID: 2, DestRelPath: "track.flac", Bytes: 5,
	}}); err != nil {
		t.Fatalf("AddItems: %v", err)
	}

	completion := &fakeDrainCompletion{}
	roots := fakeRoots{1: {Path: "/root1", FSID: "fs-a"}, 2: {Path: "/root2", FSID: "fs-b"}}
	if err := fx.run(t, fx.jobWithDrainCompletion(roots, completion), jobID); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if completion.calls != 1 {
		t.Fatalf("DrainCompletion called %d times, want 1", completion.calls)
	}
	if completion.lastRootFolderID != 1 || completion.lastMoveJobID != jobID {
		t.Errorf("DrainCompletion called with (%d, %d), want (1, %d)",
			completion.lastRootFolderID, completion.lastMoveJobID, jobID)
	}
}

// TestJob_DoesNotCallDrainCompletionForANonDrainReason proves the hook is
// specific to DRAIN jobs -- a rename/category/rebalance job's source root
// has no drain to complete.
func TestJob_DoesNotCallDrainCompletionForANonDrainReason(t *testing.T) {
	fx := newFixture(t)
	fx.writeFile(t, "/root1/track.flac", "bytes")
	objectID := fx.registerObject(t, 1, "track.flac", "bytes")

	moveJobs := library.NewMoveJobs(fx.store)
	sourceRootID := int64(1)
	jobID, err := moveJobs.Create(t.Context(), library.NewMoveJob{
		Reason: string(mover.ReasonRebalance), SourceRootID: &sourceRootID, FilesTotal: 1, BytesTotal: 5,
		PlanJSON: "{}", CreatedAt: fx.clock.Now().Unix(),
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := moveJobs.AddItems(t.Context(), jobID, []library.NewMoveItem{{
		MediaObjectID: objectID, DestRootID: 2, DestRelPath: "track.flac", Bytes: 5,
	}}); err != nil {
		t.Fatalf("AddItems: %v", err)
	}

	completion := &fakeDrainCompletion{}
	roots := fakeRoots{1: {Path: "/root1", FSID: "fs-a"}, 2: {Path: "/root2", FSID: "fs-b"}}
	if err := fx.run(t, fx.jobWithDrainCompletion(roots, completion), jobID); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if completion.calls != 0 {
		t.Errorf("DrainCompletion called %d times for a REBALANCE job, want 0", completion.calls)
	}
}

func TestActionKeyFor_DiffersPerMoveJob(t *testing.T) {
	if moverjob.ActionKeyFor(7) == moverjob.ActionKeyFor(8) {
		t.Error("ActionKeyFor does not distinguish different move jobs")
	}
}

// A rename run for one library applies its Set Permissions; a move that is no library's does not.
func TestJob_AppliesTheLibrarysPermissionsToARename(t *testing.T) {
	for _, categoryID := range []*int64{nil, new(int64)} {
		fx := newFixture(t)
		fx.writeFile(t, "/root1/Old/track.flac", "bytes")
		objectID := fx.registerObject(t, 1, "Old/track.flac", "bytes")
		moveJobs := library.NewMoveJobs(fx.store)
		jobID, err := moveJobs.Create(t.Context(), library.NewMoveJob{
			Reason: string(mover.ReasonRename), FilesTotal: 1, BytesTotal: 5,
			PlanJSON: "{}", CreatedAt: fx.clock.Now().Unix(), CategoryID: categoryID,
		})
		if err != nil {
			t.Fatalf("Create: %v", err)
		}
		if err := moveJobs.AddItems(t.Context(), jobID, []library.NewMoveItem{{
			MediaObjectID: objectID, DestRootID: 1, DestRelPath: "Artist/New/track.flac", Bytes: 5,
		}}); err != nil {
			t.Fatalf("AddItems: %v", err)
		}
		job := moverjob.NewJob(moverjob.Config{
			FS: fx.fsys, MoveJobs: moveJobs, Physical: library.NewPhysical(fx.store),
			Roots: fakeRoots{1: {Path: "/root1", FSID: "fs-a"}}, Clock: fx.clock, Logger: slog.New(slog.DiscardHandler),
			Permissions: func(int64) (mover.Permissions, bool, error) {
				return mover.Permissions{FolderMode: 0o770, FileMode: 0o660, GID: -1}, true, nil
			},
		})
		if err := fx.run(t, job, jobID); err != nil {
			t.Fatalf("Run: %v", err)
		}
		info, err := fx.fsys.Stat("/root1/Artist/New/track.flac")
		if err != nil {
			t.Fatal(err)
		}
		if changed := info.Mode.Perm() == 0o660; changed != (categoryID != nil) {
			t.Errorf("library %v: file mode %04o", categoryID, info.Mode.Perm())
		}
	}
}

// A file's companions move with it in the same item; one whose new name is taken stays, nothing is overwritten, and
// the old folder goes once it is empty (2026-10-23).
func TestJob_MovesAFilesCompanionsWithIt(t *testing.T) {
	fx := newFixture(t)
	fx.writeFile(t, "/root1/Old/ep.mkv", "episode")
	fx.writeFile(t, "/root1/Old/ep.en.srt", "subtitle")
	fx.writeFile(t, "/root1/Old/ep.nfo", "nfo")
	fx.writeFile(t, "/root1/New/ep - Pilot.nfo", "already there")
	objectID := fx.registerObject(t, 1, "Old/ep.mkv", "episode")

	moveJobs := library.NewMoveJobs(fx.store)
	jobID, err := moveJobs.Create(t.Context(), library.NewMoveJob{
		Reason: string(mover.ReasonRename), FilesTotal: 1, BytesTotal: 7, PlanJSON: "{}", CreatedAt: fx.clock.Now().Unix(),
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := moveJobs.AddItems(t.Context(), jobID, []library.NewMoveItem{{
		MediaObjectID: objectID, DestRootID: 1, DestRelPath: "New/ep - Pilot.mkv", Bytes: 7,
		Companions: []library.MoveCompanion{
			{SourceRelPath: "Old/ep.en.srt", DestRelPath: "New/ep - Pilot.en.srt"},
			{SourceRelPath: "Old/ep.nfo", DestRelPath: "New/ep - Pilot.nfo"},
		},
	}}); err != nil {
		t.Fatalf("AddItems: %v", err)
	}

	if err := fx.run(t, fx.job(fakeRoots{1: {Path: "/root1", FSID: "fs-a"}}), jobID); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := fx.readFile(t, "/root1/New/ep - Pilot.en.srt"); got != "subtitle" || fx.exists("/root1/Old/ep.en.srt") {
		t.Errorf("subtitle at its new name = %q, old one still there %v; want it moved", got, fx.exists("/root1/Old/ep.en.srt"))
	}
	if got := fx.readFile(t, "/root1/New/ep - Pilot.nfo"); got != "already there" || !fx.exists("/root1/Old/ep.nfo") {
		t.Errorf("taken nfo name holds %q, old nfo kept %v; want the file there untouched and the companion left", got, fx.exists("/root1/Old/ep.nfo"))
	}
}

// A folder renamed by hand and rescanned leaves the file's old row, missing, where a rename now puts it back: the file
// still moves from where it is, and the stale row gives way (2026-10-23, seen live).
func TestJob_RenamesBackOverTheFilesOwnMissingRow(t *testing.T) {
	fx := newFixture(t)
	fx.writeFile(t, "/root1/renamed/ep.mkv", "episode")
	objectID := fx.registerObject(t, 1, "Show/ep.mkv", "episode")
	if err := fx.store.Write(t.Context(), store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE library_path SET missing_since = 1 WHERE media_object_id = ?`, objectID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO library_path (media_object_id, root_folder_id, rel_path, link_kind, is_primary, created_at)
			VALUES (?, 1, 'renamed/ep.mkv', 'primary', 1, 2)`, objectID)
		return err
	}); err != nil {
		t.Fatalf("seed the rescan: %v", err)
	}

	moveJobs := library.NewMoveJobs(fx.store)
	jobID, err := moveJobs.Create(t.Context(), library.NewMoveJob{
		Reason: string(mover.ReasonRename), FilesTotal: 1, BytesTotal: 7, PlanJSON: "{}", CreatedAt: fx.clock.Now().Unix(),
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := moveJobs.AddItems(t.Context(), jobID, []library.NewMoveItem{{
		MediaObjectID: objectID, DestRootID: 1, DestRelPath: "Show/ep.mkv", Bytes: 7,
	}}); err != nil {
		t.Fatalf("AddItems: %v", err)
	}
	if err := fx.run(t, fx.job(fakeRoots{1: {Path: "/root1", FSID: "fs-a"}}), jobID); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if got := fx.readFile(t, "/root1/Show/ep.mkv"); got != "episode" || fx.exists("/root1/renamed/ep.mkv") {
		t.Errorf("file at its new name = %q, old one still there %v; want it moved", got, fx.exists("/root1/renamed/ep.mkv"))
	}
	paths, err := library.NewPhysical(fx.store).PathsForObject(t.Context(), objectID)
	if err != nil {
		t.Fatalf("PathsForObject: %v", err)
	}
	if len(paths) != 1 || paths[0].RelPath != "Show/ep.mkv" || paths[0].MissingSince.Valid {
		t.Errorf("paths = %+v, want the one present row at Show/ep.mkv", paths)
	}
}

// A copy to another library places the file and its companions on the other root and records the copy as a further
// path of the same file; the source stays (plan 10-libraries L3).
func TestJob_CopiesAFileToAnotherLibrarysRoot(t *testing.T) {
	fx := newFixture(t)
	fx.writeFile(t, "/root1/Show/ep.mkv", "episode")
	fx.writeFile(t, "/root1/Show/ep.en.srt", "subtitle")
	objectID := fx.registerObject(t, 1, "Show/ep.mkv", "episode")

	moveJobs := library.NewMoveJobs(fx.store)
	jobID, err := moveJobs.Create(t.Context(), library.NewMoveJob{
		Reason: string(mover.ReasonCategory), FilesTotal: 1, BytesTotal: 7, PlanJSON: "{}", CreatedAt: fx.clock.Now().Unix(),
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := moveJobs.AddItems(t.Context(), jobID, []library.NewMoveItem{{
		MediaObjectID: objectID, DestRootID: 2, DestRelPath: "Show/ep.mkv", Bytes: 7, KeepSource: true,
		Companions: []library.MoveCompanion{{SourceRelPath: "Show/ep.en.srt", DestRelPath: "Show/ep.en.srt"}},
	}}); err != nil {
		t.Fatalf("AddItems: %v", err)
	}
	if err := fx.run(t, fx.job(fakeRoots{1: {Path: "/root1", FSID: "fs-a"}, 2: {Path: "/root2", FSID: "fs-b"}}), jobID); err != nil {
		t.Fatalf("Run: %v", err)
	}

	for _, file := range []string{"/root1/Show/ep.mkv", "/root2/Show/ep.mkv", "/root1/Show/ep.en.srt", "/root2/Show/ep.en.srt"} {
		if !fx.exists(file) {
			t.Errorf("%s is missing; a copy keeps the source and places the copy", file)
		}
	}
	paths, err := library.NewPhysical(fx.store).PathsForObject(t.Context(), objectID)
	if err != nil {
		t.Fatalf("PathsForObject: %v", err)
	}
	var where []string
	for _, p := range paths {
		where = append(where, fmt.Sprintf("%d:%s primary=%d", p.RootFolderID, p.RelPath, p.IsPrimary))
	}
	if want := []string{"1:Show/ep.mkv primary=1", "2:Show/ep.mkv primary=0"}; !reflect.DeepEqual(where, want) {
		t.Errorf("paths = %v, want %v", where, want)
	}
}

// Invariant 77: when the repoint fails, the source is still the only record of the file and must stay.
func TestJob_AFailedRepointKeepsTheSource(t *testing.T) {
	fx := newFixture(t)
	fx.writeFile(t, "/root1/Artist/Album/track.flac", "the bytes")
	objectID := fx.registerObject(t, 1, "Artist/Album/track.flac", "the bytes")
	fx.registerObject(t, 2, "Artist/Album/track.flac", "other file") // owns the destination path, so the repoint is refused

	moveJobs := library.NewMoveJobs(fx.store)
	jobID, err := moveJobs.Create(t.Context(), library.NewMoveJob{
		Reason: string(mover.ReasonCategory), FilesTotal: 1, BytesTotal: 9, PlanJSON: "{}", CreatedAt: fx.clock.Now().Unix(),
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := moveJobs.AddItems(t.Context(), jobID, []library.NewMoveItem{{
		MediaObjectID: objectID, DestRootID: 2, DestRelPath: "Artist/Album/track.flac", Bytes: 9,
	}}); err != nil {
		t.Fatalf("AddItems: %v", err)
	}
	roots := fakeRoots{1: {Path: "/root1", FSID: "fs-a"}, 2: {Path: "/root2", FSID: "fs-b"}}
	if err := fx.run(t, fx.job(roots), jobID); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if got := fx.readFile(t, "/root1/Artist/Album/track.flac"); got != "the bytes" {
		t.Errorf("source = %q, want it kept after the repoint failed", got)
	}
	items, err := moveJobs.ListItems(t.Context(), jobID)
	if err != nil {
		t.Fatalf("ListItems: %v", err)
	}
	if len(items) != 1 || items[0].State == library.MoveItemDone {
		t.Errorf("items = %+v, want the item not done", items)
	}
}

// A rename on one filesystem has no copy to fall back on, so a refused repoint puts the file back under its recorded name.
func TestJob_AFailedRepointPutsARenamedFileBack(t *testing.T) {
	fx := newFixture(t)
	fx.writeFile(t, "/root1/Artist/Album/track.flac", "the bytes")
	objectID := fx.registerObject(t, 1, "Artist/Album/track.flac", "the bytes")
	fx.registerObject(t, 1, "Artist/New/track.flac", "other file") // owns the destination path, so the repoint is refused
	moveJobs := library.NewMoveJobs(fx.store)
	jobID := fx.moveOne(t, objectID, "Artist/New/track.flac")

	if err := fx.run(t, fx.job(fakeRoots{1: {Path: "/root1", FSID: "fs-a"}}), jobID); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if !fx.exists("/root1/Artist/Album/track.flac") || fx.exists("/root1/Artist/New") {
		t.Error("the file was not put back under its recorded name")
	}
	items, err := moveJobs.ListItems(t.Context(), jobID)
	if err != nil {
		t.Fatalf("ListItems: %v", err)
	}
	if len(items) != 1 || items[0].State != library.MoveItemFailed {
		t.Errorf("items = %+v, want the item failed", items)
	}
}

// stoppingFS ends the run's context at the first rename, as a shutdown in the middle of a file does.
type stoppingFS struct {
	fsx.FS
	stop context.CancelFunc
}

func (s stoppingFS) Rename(string, string) error {
	s.stop()
	return context.Canceled
}

func TestJob_AShutdownLeavesTheItemPending(t *testing.T) {
	fx := newFixture(t)
	fx.writeFile(t, "/root1/Artist/Album/track.flac", "the bytes")
	objectID := fx.registerObject(t, 1, "Artist/Album/track.flac", "the bytes")
	jobID := fx.moveOne(t, objectID, "Artist/New/track.flac")
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	fx.fsys = stoppingFS{FS: fx.fsys, stop: stop}
	data, err := json.Marshal(moverjob.Payload{MoveJobID: jobID})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}

	err = fx.job(fakeRoots{1: {Path: "/root1", FSID: "fs-a"}}).Run(ctx, jobs.Job{Type: moverjob.JobType, Payload: data})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Run = %v, want context.Canceled", err)
	}
	items, err := library.NewMoveJobs(fx.store).ListItems(t.Context(), jobID)
	if err != nil {
		t.Fatalf("ListItems: %v", err)
	}
	if len(items) != 1 || items[0].State != library.MoveItemPending {
		t.Errorf("items = %+v, want the item pending", items)
	}
}

// A crash between repoint and unlink leaves the old path; resuming removes it only when it still matches the new copy.
func TestJob_ResumeKeepsAnOldSourceWhoseContentDiffers(t *testing.T) {
	for _, tc := range []struct {
		name, oldContent string
		wantKept         bool
		savedPlan        bool
	}{
		{"identical copy is removed", "the bytes", false, false},
		{"same size, different bytes is kept", "thE bytes", true, false},
		{"older job: identical copy is removed by the saved plan", "the bytes", false, true},
	} {
		fx := newFixture(t)
		fx.writeFile(t, "/root2/Artist/Album/track.flac", "the bytes")
		fx.writeFile(t, "/root1/Artist/Album/track.flac", tc.oldContent)
		objectID := fx.registerObject(t, 2, "Artist/Album/track.flac", "the bytes")

		plan, err := json.Marshal(mover.MovePlan{Moves: []mover.PlannedMove{{
			MediaObjectID: objectID, SourceRootFolderID: 1, SourceRelPath: "Artist/Album/track.flac",
			DestRootFolderID: 2, DestRelPath: "Artist/Album/track.flac", SizeBytes: 9,
		}}})
		if err != nil {
			t.Fatalf("marshal plan: %v", err)
		}
		item := library.NewMoveItem{
			MediaObjectID: objectID, DestRootID: 2, DestRelPath: "Artist/Album/track.flac", Bytes: 9,
			SourceRootID: 1, SourceRelPath: "Artist/Album/track.flac",
		}
		planJSON := ""
		if tc.savedPlan {
			planJSON, item.SourceRootID, item.SourceRelPath = string(plan), 0, ""
		}
		moveJobs := library.NewMoveJobs(fx.store)
		jobID, err := moveJobs.Create(t.Context(), library.NewMoveJob{
			Reason: string(mover.ReasonCategory), FilesTotal: 1, BytesTotal: 9, PlanJSON: planJSON, CreatedAt: fx.clock.Now().Unix(),
		})
		if err != nil {
			t.Fatalf("Create: %v", err)
		}
		if err := moveJobs.AddItems(t.Context(), jobID, []library.NewMoveItem{item}); err != nil {
			t.Fatalf("AddItems: %v", err)
		}
		roots := fakeRoots{1: {Path: "/root1", FSID: "fs-a"}, 2: {Path: "/root2", FSID: "fs-b"}}
		if err := fx.run(t, fx.job(roots), jobID); err != nil {
			t.Fatalf("%s: Run: %v", tc.name, err)
		}
		if kept := fx.exists("/root1/Artist/Album/track.flac"); kept != tc.wantKept {
			t.Errorf("%s: old source kept = %v, want %v", tc.name, kept, tc.wantKept)
		}
	}
}

// A move stopped after any step is finished by running the job again, and the file is never lost on the way.
func TestJob_ResumesFromEveryStep(t *testing.T) {
	const from, to, content = "Artist/Album/track.flac", "Artist/Album/track.flac", "the bytes"
	for _, tc := range []struct {
		stoppedAfter       string
		oldThere, newThere bool
		recorded           int64
	}{
		{"planning", true, false, 1},
		{"copy and verify", true, true, 1},
		{"recording the new path", true, true, 2},
		{"removing the old copy", false, true, 2},
	} {
		fx := newFixture(t)
		if tc.oldThere {
			fx.writeFile(t, "/root1/"+from, content)
		}
		if tc.newThere {
			fx.writeFile(t, "/root2/"+to, content)
		}
		objectID := fx.registerObject(t, tc.recorded, from, content)
		moveJobs := library.NewMoveJobs(fx.store)
		jobID, err := moveJobs.Create(t.Context(), library.NewMoveJob{
			Reason: string(mover.ReasonCategory), FilesTotal: 1, BytesTotal: 9, PlanJSON: "{}", CreatedAt: fx.clock.Now().Unix(),
		})
		if err != nil {
			t.Fatalf("Create: %v", err)
		}
		if err := moveJobs.AddItems(t.Context(), jobID, []library.NewMoveItem{{
			MediaObjectID: objectID, DestRootID: 2, DestRelPath: to, Bytes: 9, SourceRootID: 1, SourceRelPath: from,
		}}); err != nil {
			t.Fatalf("AddItems: %v", err)
		}
		roots := fakeRoots{1: {Path: "/root1", FSID: "fs-a"}, 2: {Path: "/root2", FSID: "fs-b"}}

		if err := fx.run(t, fx.job(roots), jobID); err != nil {
			t.Fatalf("stopped after %s: Run: %v", tc.stoppedAfter, err)
		}

		items, err := moveJobs.ListItems(t.Context(), jobID)
		if err != nil {
			t.Fatalf("ListItems: %v", err)
		}
		if fx.exists("/root1/"+from) || !fx.exists("/root2/"+to) || items[0].State != library.MoveItemDone {
			t.Errorf("stopped after %s: old there %v, new there %v, item %s", tc.stoppedAfter,
				fx.exists("/root1/"+from), fx.exists("/root2/"+to), items[0].State)
		}
	}
}

// TestJob_PausedOrCancelledJobMovesNothing proves the loop honours the state a person set, and a resume carries on.
func TestJob_PausedOrCancelledJobMovesNothing(t *testing.T) {
	fx := newFixture(t)
	fx.writeFile(t, "/root1/a.flac", "aaaa")
	id := fx.registerObject(t, 1, "a.flac", "aaaa")
	moveJobs := library.NewMoveJobs(fx.store)
	jobID, err := moveJobs.Create(t.Context(), library.NewMoveJob{
		Reason: string(mover.ReasonRebalance), FilesTotal: 1, BytesTotal: 4, PlanJSON: "{}", CreatedAt: fx.clock.Now().Unix(),
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := moveJobs.AddItems(t.Context(), jobID, []library.NewMoveItem{{MediaObjectID: id, DestRootID: 2, DestRelPath: "a.flac", Bytes: 4}}); err != nil {
		t.Fatalf("AddItems: %v", err)
	}
	roots := fakeRoots{1: {Path: "/root1", FSID: "fs-a"}, 2: {Path: "/root2", FSID: "fs-b"}}

	if changed, err := moveJobs.Pause(t.Context(), jobID); err != nil || !changed {
		t.Fatalf("Pause = %v, %v; want true, nil", changed, err)
	}
	if err := fx.run(t, fx.job(roots), jobID); err != nil {
		t.Fatalf("Run paused: %v", err)
	}
	if fx.exists("/root2/a.flac") {
		t.Fatal("a paused job moved a file")
	}

	if changed, err := moveJobs.Resume(t.Context(), jobID); err != nil || !changed {
		t.Fatalf("Resume = %v, %v; want true, nil", changed, err)
	}
	if err := fx.run(t, fx.job(roots), jobID); err != nil {
		t.Fatalf("Run resumed: %v", err)
	}
	if got := fx.readFile(t, "/root2/a.flac"); got != "aaaa" {
		t.Errorf("resumed job's file = %q, want aaaa", got)
	}
	if changed, _ := moveJobs.Cancel(t.Context(), jobID, 1); changed {
		t.Error("a finished job was cancelled")
	}
}

func TestJob_CancelledJobMovesNothingAndCannotResume(t *testing.T) {
	fx := newFixture(t)
	fx.writeFile(t, "/root1/a.flac", "aaaa")
	id := fx.registerObject(t, 1, "a.flac", "aaaa")
	moveJobs := library.NewMoveJobs(fx.store)
	jobID, err := moveJobs.Create(t.Context(), library.NewMoveJob{
		Reason: string(mover.ReasonRebalance), FilesTotal: 1, BytesTotal: 4, PlanJSON: "{}", CreatedAt: fx.clock.Now().Unix(),
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := moveJobs.AddItems(t.Context(), jobID, []library.NewMoveItem{{MediaObjectID: id, DestRootID: 2, DestRelPath: "a.flac", Bytes: 4}}); err != nil {
		t.Fatalf("AddItems: %v", err)
	}
	if changed, err := moveJobs.Cancel(t.Context(), jobID, fx.clock.Now().Unix()); err != nil || !changed {
		t.Fatalf("Cancel = %v, %v; want true, nil", changed, err)
	}
	roots := fakeRoots{1: {Path: "/root1", FSID: "fs-a"}, 2: {Path: "/root2", FSID: "fs-b"}}
	if err := fx.run(t, fx.job(roots), jobID); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if fx.exists("/root2/a.flac") {
		t.Error("a cancelled job moved a file")
	}
	if changed, _ := moveJobs.Resume(t.Context(), jobID); changed {
		t.Error("a cancelled job was resumed")
	}
}

// A store error after the bytes moved must not end the item: FAILED is terminal, and the library row would
// keep naming a path that no longer holds the file.
func TestJob_ARecordingErrorAfterTheMoveIsRetriedNotFailed(t *testing.T) {
	fx := newFixture(t)
	fx.writeFile(t, "/root1/Old/track.flac", "same-fs bytes")
	objectID := fx.registerObject(t, 1, "Old/track.flac", "same-fs bytes")

	moveJobs := library.NewMoveJobs(fx.store)
	jobID, err := moveJobs.Create(t.Context(), library.NewMoveJob{
		Reason: string(mover.ReasonRename), FilesTotal: 1, BytesTotal: 13, PlanJSON: "{}", CreatedAt: fx.clock.Now().Unix(),
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := moveJobs.AddItems(t.Context(), jobID, []library.NewMoveItem{{
		MediaObjectID: objectID, DestRootID: 1, DestRelPath: "New/track.flac", Bytes: 13,
	}}); err != nil {
		t.Fatalf("AddItems: %v", err)
	}
	roots := fakeRoots{1: {Path: "/root1", FSID: "fs-a"}}

	if _, err := fx.store.WriteDB().ExecContext(t.Context(),
		`CREATE TRIGGER refuse_relocation BEFORE UPDATE ON library_path BEGIN SELECT RAISE(ABORT, 'injected'); END`); err != nil {
		t.Fatalf("create trigger: %v", err)
	}
	if err := fx.run(t, fx.job(roots), jobID); err == nil {
		t.Fatal("Run succeeded although the relocation could not be recorded")
	}
	items, err := moveJobs.ListItems(t.Context(), jobID)
	if err != nil {
		t.Fatalf("ListItems: %v", err)
	}
	if len(items) != 1 || items[0].State == library.MoveItemFailed || items[0].State == library.MoveItemDone {
		t.Fatalf("items = %+v, want one item still to be finished", items)
	}

	if _, err := fx.store.WriteDB().ExecContext(t.Context(), `DROP TRIGGER refuse_relocation`); err != nil {
		t.Fatalf("drop trigger: %v", err)
	}
	if err := fx.run(t, fx.job(roots), jobID); err != nil {
		t.Fatalf("second Run: %v", err)
	}
	items, _ = moveJobs.ListItems(t.Context(), jobID)
	if len(items) != 1 || items[0].State != library.MoveItemDone {
		t.Fatalf("items = %+v, want one DONE item", items)
	}
	paths, err := library.NewPhysical(fx.store).PathsForObject(t.Context(), objectID)
	if err != nil {
		t.Fatalf("PathsForObject: %v", err)
	}
	if len(paths) != 1 || paths[0].RelPath != "New/track.flac" {
		t.Fatalf("paths = %+v, want the one path relocated", paths)
	}
}

// A shared file's further path is renamed on its own: the item names the path, so the primary stays where it is.
func TestJob_RenamesTheFurtherPathAnItemNamesAndLeavesThePrimary(t *testing.T) {
	fx := newFixture(t)
	fx.writeFile(t, "/root1/Show A/ep.mkv", "bytes")
	fx.writeFile(t, "/root1/Show B/ep.mkv", "bytes")
	objectID := fx.registerObject(t, 1, "Show A/ep.mkv", "bytes")
	if err := library.NewObjectLinks(fx.store).AddLinkedPath(t.Context(), objectID, 1, "Show B/ep.mkv", library.LinkHardlink, 6); err != nil {
		t.Fatal(err)
	}

	moveJobs := library.NewMoveJobs(fx.store)
	jobID, err := moveJobs.Create(t.Context(), library.NewMoveJob{
		Reason: string(mover.ReasonRename), FilesTotal: 1, BytesTotal: 5, PlanJSON: "{}", CreatedAt: fx.clock.Now().Unix(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := moveJobs.AddItems(t.Context(), jobID, []library.NewMoveItem{{
		MediaObjectID: objectID, SourceRootID: 1, SourceRelPath: "Show B/ep.mkv", DestRootID: 1, DestRelPath: "Show B/Season 1/ep.mkv", Bytes: 5,
	}}); err != nil {
		t.Fatal(err)
	}
	if err := fx.run(t, fx.job(fakeRoots{1: {Path: "/root1", FSID: "fs-a"}}), jobID); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if !fx.exists("/root1/Show B/Season 1/ep.mkv") || fx.exists("/root1/Show B/ep.mkv") || !fx.exists("/root1/Show A/ep.mkv") {
		t.Error("the named path was not the one renamed, or the primary moved")
	}
	paths, err := library.NewPhysical(fx.store).PathsForObject(t.Context(), objectID)
	if err != nil {
		t.Fatal(err)
	}
	var rels []string
	for _, path := range paths {
		rels = append(rels, path.RelPath)
	}
	if len(rels) != 2 || rels[0] != "Show A/ep.mkv" || rels[1] != "Show B/Season 1/ep.mkv" {
		t.Errorf("paths = %v, want the primary unchanged and the further one renamed", rels)
	}
}
