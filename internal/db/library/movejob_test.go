package library_test

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
)

func TestMoveJobs_CreateAndGet(t *testing.T) {
	opened, _ := newLibrary(t)
	jobs := library.NewMoveJobs(opened)
	ctx := t.Context()

	id, err := jobs.Create(ctx, library.NewMoveJob{
		Reason: "DRAIN", FilesTotal: 2, BytesTotal: 300,
		PlanJSON: "{}", CreatedAt: 100,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	got, err := jobs.Get(ctx, id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.State != library.MoveJobPlanned || got.FilesTotal != 2 || got.BytesTotal != 300 {
		t.Errorf("job = %+v, want PLANNED/2/300", got)
	}
}

func TestMoveJobs_AddItemsAndWorkThroughThem(t *testing.T) {
	opened, _ := newLibrary(t)
	jobs := library.NewMoveJobs(opened)
	ctx := t.Context()

	id, err := jobs.Create(ctx, library.NewMoveJob{
		Reason: "REBALANCE", FilesTotal: 2, BytesTotal: 300, PlanJSON: "{}", CreatedAt: 100,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := jobs.AddItems(ctx, id, []library.NewMoveItem{
		{MediaObjectID: 1, AffinityKey: "a", DestRootID: 2, DestRelPath: "New/1.flac", Bytes: 100},
		{MediaObjectID: 2, AffinityKey: "a", DestRootID: 2, DestRelPath: "New/2.flac", Bytes: 200},
	}); err != nil {
		t.Fatalf("AddItems: %v", err)
	}

	if err := jobs.SetRunning(ctx, id); err != nil {
		t.Fatalf("SetRunning: %v", err)
	}
	got, err := jobs.Get(ctx, id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.State != library.MoveJobRunning {
		t.Errorf("State = %q, want RUNNING", got.State)
	}

	first, err := jobs.NextPendingItem(ctx, id)
	if err != nil {
		t.Fatalf("NextPendingItem: %v", err)
	}
	if first.MediaObjectID != 1 || first.State != library.MoveItemPending {
		t.Fatalf("first = %+v, want media object 1, PENDING", first)
	}
	if err := jobs.SetItemState(ctx, id, first.MediaObjectID, library.MoveItemDone, ""); err != nil {
		t.Fatalf("SetItemState: %v", err)
	}

	second, err := jobs.NextPendingItem(ctx, id)
	if err != nil {
		t.Fatalf("NextPendingItem: %v", err)
	}
	if second.MediaObjectID != 2 {
		t.Fatalf("second = %+v, want media object 2 (1 is already DONE)", second)
	}
	if err := jobs.SetItemState(ctx, id, second.MediaObjectID, library.MoveItemDone, ""); err != nil {
		t.Fatalf("SetItemState: %v", err)
	}

	got, err = jobs.Get(ctx, id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.FilesDone != 2 || got.BytesDone != 300 {
		t.Errorf("progress = %+v, want files_done=2 bytes_done=300", got)
	}

	if _, err := jobs.NextPendingItem(ctx, id); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("NextPendingItem after every item is DONE = %v, want sql.ErrNoRows", err)
	}

	if err := jobs.Finish(ctx, id, library.MoveJobDone, 200, ""); err != nil {
		t.Fatalf("Finish: %v", err)
	}
	done, err := jobs.List(ctx, library.MoveJobDone)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(done) != 1 || done[0].ID != id {
		t.Fatalf("done sessions = %+v, want just this one", done)
	}
}

func TestMoveJobs_SetItemStateRecordsAnError(t *testing.T) {
	opened, _ := newLibrary(t)
	jobs := library.NewMoveJobs(opened)
	ctx := t.Context()

	id, err := jobs.Create(ctx, library.NewMoveJob{
		Reason: "RENAME", FilesTotal: 1, BytesTotal: 100, PlanJSON: "{}", CreatedAt: 100,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := jobs.AddItems(ctx, id, []library.NewMoveItem{
		{MediaObjectID: 1, DestRootID: 2, DestRelPath: "New/1.flac", Bytes: 100},
	}); err != nil {
		t.Fatalf("AddItems: %v", err)
	}
	if err := jobs.SetItemState(ctx, id, 1, library.MoveItemFailed, "disk full"); err != nil {
		t.Fatalf("SetItemState: %v", err)
	}

	items, err := jobs.ListItems(ctx, id)
	if err != nil {
		t.Fatalf("ListItems: %v", err)
	}
	if len(items) != 1 || items[0].State != library.MoveItemFailed || items[0].Error != "disk full" {
		t.Fatalf("items = %+v, want one FAILED item with the error recorded", items)
	}
}

// A big library's plan is megabytes: the job's reads and the lists leave it out, and a finished job drops it.
func TestMoveJobs_ThePlanIsReadOnlyByItsOwnQueryAndDroppedWhenDone(t *testing.T) {
	opened, _ := newLibrary(t)
	jobs := library.NewMoveJobs(opened)
	ctx := t.Context()
	plan := `{"moves":"` + strings.Repeat("x", 5<<20) + `"}`
	id, err := jobs.Create(ctx, library.NewMoveJob{Reason: "RENAME", FilesTotal: 1, BytesTotal: 1, PlanJSON: plan, CreatedAt: 100})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	got, err := jobs.Get(ctx, id)
	if err != nil || got.PlanJSON != "" {
		t.Fatalf("Get = %d bytes of plan, %v; want none", len(got.PlanJSON), err)
	}
	listed, err := jobs.List(ctx, "")
	if err != nil || len(listed) != 1 || listed[0].PlanJSON != "" {
		t.Fatalf("List = %+v, %v; want the job without its plan", listed, err)
	}
	if read, err := jobs.Plan(ctx, id); err != nil || read != plan {
		t.Fatalf("Plan = %d bytes, %v; want the stored plan", len(read), err)
	}

	if err := jobs.Finish(ctx, id, library.MoveJobDone, 200, ""); err != nil {
		t.Fatalf("Finish: %v", err)
	}
	if read, err := jobs.Plan(ctx, id); err != nil || read != "" {
		t.Errorf("Plan after DONE = %d bytes, %v; want it dropped", len(read), err)
	}
}

func TestMoveJobs_DeleteOldFinishedKeepsRunningFailedAndRecentOnes(t *testing.T) {
	opened, _ := newLibrary(t)
	jobs := library.NewMoveJobs(opened)
	ctx := t.Context()
	create := func(state string, finishedAt int64) int64 {
		id, err := jobs.Create(ctx, library.NewMoveJob{Reason: "DRAIN", FilesTotal: 1, BytesTotal: 1, PlanJSON: "{}", CreatedAt: 1})
		if err != nil {
			t.Fatal(err)
		}
		if err := jobs.Finish(ctx, id, state, finishedAt, ""); err != nil {
			t.Fatal(err)
		}
		return id
	}
	done, cancelled, failed := create(library.MoveJobDone, 100), create(library.MoveJobCancelled, 100), create(library.MoveJobFailed, 100)
	recent := create(library.MoveJobDone, 5000)

	if deleted, err := jobs.DeleteOldFinished(ctx, 1000, 200); err != nil || deleted != 2 {
		t.Fatalf("deleted %d, %v; want the done and the cancelled job", deleted, err)
	}
	for id, wantGone := range map[int64]bool{done: true, cancelled: true, failed: false, recent: false} {
		_, err := jobs.Get(ctx, id)
		if gone := err != nil; gone != wantGone {
			t.Errorf("move job %d gone = %v, want %v", id, gone, wantGone)
		}
	}
}

func TestMoveJobs_AnItemCountsOnceAndFinishRepairsTheTotals(t *testing.T) {
	opened, _ := newLibrary(t)
	jobs := library.NewMoveJobs(opened)
	id, err := jobs.Create(t.Context(), library.NewMoveJob{Reason: "REBALANCE", FilesTotal: 2, BytesTotal: 300, PlanJSON: "{}", CreatedAt: 100})
	if err != nil {
		t.Fatal(err)
	}
	if err := jobs.AddItems(t.Context(), id, []library.NewMoveItem{
		{MediaObjectID: 1, DestRootID: 2, DestRelPath: "1.flac", Bytes: 100}, {MediaObjectID: 2, DestRootID: 2, DestRelPath: "2.flac", Bytes: 200},
	}); err != nil {
		t.Fatal(err)
	}
	progress := func(step string, files, bytes int64) {
		t.Helper()
		if got, err := jobs.Get(t.Context(), id); err != nil || got.FilesDone != files || got.BytesDone != bytes {
			t.Errorf("%s: %d files and %d bytes done, %v, want %d and %d", step, got.FilesDone, got.BytesDone, err, files, bytes)
		}
	}
	for _, state := range []string{library.MoveItemVerified, library.MoveItemDone, library.MoveItemDone} {
		if err := jobs.SetItemState(t.Context(), id, 1, state, ""); err != nil {
			t.Fatal(err)
		}
	}
	progress("one item, done twice", 1, 100)
	err = opened.Write(t.Context(), 0, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE move_job SET files_done = 9, bytes_done = 9 WHERE id = ?", id)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := jobs.Finish(t.Context(), id, library.MoveJobDone, 200, ""); err != nil {
		t.Fatal(err)
	}
	progress("finished", 1, 100)
}
