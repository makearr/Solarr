package library_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
)

func TestImportSessions_CreateAndGet(t *testing.T) {
	opened, _ := newLibrary(t)
	sessions := library.NewImportSessions(opened)
	ctx := t.Context()

	id, err := sessions.Create(ctx, library.NewSession{
		SourcePath: "/downloads/messy", Origin: library.ImportOriginManual,
		Threshold: 0.9, StartedAt: 100,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	got, err := sessions.Get(ctx, id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.State != library.ImportInspecting {
		t.Errorf("State = %q, want %q", got.State, library.ImportInspecting)
	}
	if got.SourcePath != "/downloads/messy" || got.Origin != library.ImportOriginManual {
		t.Errorf("SourcePath/Origin = %q/%q, want /downloads/messy/manual", got.SourcePath, got.Origin)
	}
	if got.UnitsTotal != 0 || got.UnitsCommitted != 0 || got.UnitsQueued != 0 {
		t.Errorf("counts = %d/%d/%d, want all zero", got.UnitsTotal, got.UnitsCommitted, got.UnitsQueued)
	}
	if got.AcquisitionID != nil || got.CategoryID != nil || got.FinishedAt != nil {
		t.Errorf("optional fields should be nil on a fresh session: %+v", got)
	}
}

func TestImportSessions_AddUnitsRecomputesCounts(t *testing.T) {
	opened, _ := newLibrary(t)
	sessions := library.NewImportSessions(opened)
	ctx := t.Context()

	id, err := sessions.Create(ctx, library.NewSession{
		SourcePath: "/downloads/messy", Origin: library.ImportOriginManual, Threshold: 0.9, StartedAt: 100,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	ids, err := sessions.AddUnits(ctx, id, []library.NewUnit{
		{RelPath: "Artist A/Album 1", Shape: library.UnitSet, FileCount: 10, Bytes: 1000, EvidenceJSON: "{}"},
		{RelPath: "Artist B/Album 2", Shape: library.UnitSet, FileCount: 8, Bytes: 800, EvidenceJSON: "{}"},
	})
	if err != nil {
		t.Fatalf("AddUnits: %v", err)
	}
	if len(ids) != 2 || ids[0] == 0 || ids[1] == 0 || ids[0] == ids[1] {
		t.Errorf("AddUnits ids = %v, want 2 distinct non-zero ids", ids)
	}

	got, err := sessions.Get(ctx, id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.UnitsTotal != 2 || got.UnitsQueued != 2 || got.UnitsCommitted != 0 {
		t.Errorf("counts = total=%d queued=%d committed=%d, want 2/2/0",
			got.UnitsTotal, got.UnitsQueued, got.UnitsCommitted)
	}
	if got.BytesImported != 0 {
		t.Errorf("BytesImported = %d, want 0 -- nothing has committed yet", got.BytesImported)
	}

	units, err := sessions.ListUnits(ctx, id)
	if err != nil {
		t.Fatalf("ListUnits: %v", err)
	}
	if len(units) != 2 {
		t.Fatalf("len(units) = %d, want 2", len(units))
	}
	for _, u := range units {
		if u.Decision != library.UnitQueue {
			t.Errorf("unit %d decision = %q, want %q (the default before IDENTIFY exists)",
				u.ID, u.Decision, library.UnitQueue)
		}
		if u.WorkID != nil || u.EditionID != nil {
			t.Errorf("unit %d should have no identity yet: %+v", u.ID, u)
		}
	}
}

func TestImportSessions_ListUnitsPagePaginatesAndFiltersByDecision(t *testing.T) {
	opened, _ := newLibrary(t)
	sessions := library.NewImportSessions(opened)
	ctx := t.Context()

	id, err := sessions.Create(ctx, library.NewSession{
		SourcePath: "/downloads/messy", Origin: library.ImportOriginManual, Threshold: 0.9, StartedAt: 100,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	ids, err := sessions.AddUnits(ctx, id, []library.NewUnit{
		{RelPath: "Album 1", Shape: library.UnitSet, FileCount: 1, Bytes: 100, EvidenceJSON: "{}"},
		{RelPath: "Album 2", Shape: library.UnitSet, FileCount: 1, Bytes: 100, EvidenceJSON: "{}"},
		{RelPath: "Album 3", Shape: library.UnitSet, FileCount: 1, Bytes: 100, EvidenceJSON: "{}"},
	})
	if err != nil {
		t.Fatalf("AddUnits: %v", err)
	}
	created := createWork(t, opened, "music", "Album 1")
	if err := sessions.SetUnitDecisions(ctx, id, []library.UnitDecision{
		{UnitID: ids[0], Decision: library.UnitCommit, Confidence: 0.96, WorkID: &created.ID},
	}); err != nil {
		t.Fatalf("SetUnitDecisions: %v", err)
	}

	page1, err := sessions.ListUnitsPage(ctx, id, 0, "", 2)
	if err != nil {
		t.Fatalf("ListUnitsPage: %v", err)
	}
	if len(page1) != 2 || page1[0].RelPath != "Album 1" || page1[1].RelPath != "Album 2" {
		t.Fatalf("page1 = %+v, want Album 1 then Album 2", page1)
	}

	page2, err := sessions.ListUnitsPage(ctx, id, page1[len(page1)-1].ID, "", 2)
	if err != nil {
		t.Fatalf("ListUnitsPage: %v", err)
	}
	if len(page2) != 1 || page2[0].RelPath != "Album 3" {
		t.Fatalf("page2 = %+v, want just Album 3", page2)
	}

	committed, err := sessions.ListUnitsPage(ctx, id, 0, library.UnitCommit, 10)
	if err != nil {
		t.Fatalf("ListUnitsPage filtered: %v", err)
	}
	if len(committed) != 1 || committed[0].RelPath != "Album 1" {
		t.Fatalf("committed = %+v, want only Album 1", committed)
	}
}

func TestImportSessions_SetUnitDecisionsRecomputesCounts(t *testing.T) {
	opened, _ := newLibrary(t)
	sessions := library.NewImportSessions(opened)
	ctx := t.Context()

	id, err := sessions.Create(ctx, library.NewSession{
		SourcePath: "/downloads/messy", Origin: library.ImportOriginManual, Threshold: 0.9, StartedAt: 100,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := sessions.AddUnits(ctx, id, []library.NewUnit{
		{RelPath: "Artist A/Album 1", Shape: library.UnitSet, FileCount: 10, Bytes: 1000, EvidenceJSON: "{}"},
		{RelPath: "Artist B/Album 2", Shape: library.UnitSet, FileCount: 8, Bytes: 800, EvidenceJSON: "{}"},
	}); err != nil {
		t.Fatalf("AddUnits: %v", err)
	}

	units, err := sessions.ListUnits(ctx, id)
	if err != nil {
		t.Fatalf("ListUnits: %v", err)
	}
	// import_unit.work_id has a real FK to work(id) -- a fake id would fail it.
	created := createWork(t, opened, "music", "Album 1")
	work := created.ID
	if err := sessions.SetUnitDecisions(ctx, id, []library.UnitDecision{
		{UnitID: units[0].ID, Decision: library.UnitCommit, Confidence: 0.96, WorkID: &work},
	}); err != nil {
		t.Fatalf("SetUnitDecisions: %v", err)
	}

	got, err := sessions.Get(ctx, id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.UnitsCommitted != 1 || got.UnitsQueued != 1 {
		t.Errorf("committed/queued = %d/%d, want 1/1", got.UnitsCommitted, got.UnitsQueued)
	}
	if got.BytesImported != 1000 {
		t.Errorf("BytesImported = %d, want 1000 (only the committed unit's bytes)", got.BytesImported)
	}

	committed, err := sessions.ListUnits(ctx, id)
	if err != nil {
		t.Fatalf("ListUnits: %v", err)
	}
	if committed[0].Decision != library.UnitCommit || committed[0].WorkID == nil || *committed[0].WorkID != work {
		t.Errorf("unit 0 = %+v, want Decision=COMMIT WorkID=%d", committed[0], work)
	}
}

func TestImportSessions_Finish(t *testing.T) {
	opened, _ := newLibrary(t)
	sessions := library.NewImportSessions(opened)
	ctx := t.Context()

	id, err := sessions.Create(ctx, library.NewSession{
		SourcePath: "/downloads/messy", Origin: library.ImportOriginManual, Threshold: 0.9, StartedAt: 100,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if err := sessions.Finish(ctx, id, library.ImportFailed, 200, "disk full"); err != nil {
		t.Fatalf("Finish: %v", err)
	}

	got, err := sessions.Get(ctx, id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.State != library.ImportFailed {
		t.Errorf("State = %q, want %q", got.State, library.ImportFailed)
	}
	if got.FinishedAt == nil || *got.FinishedAt != 200 {
		t.Errorf("FinishedAt = %v, want 200", got.FinishedAt)
	}
	if got.Error != "disk full" {
		t.Errorf("Error = %q, want %q", got.Error, "disk full")
	}
}

func TestImportSessions_ListFiltersByState(t *testing.T) {
	opened, _ := newLibrary(t)
	sessions := library.NewImportSessions(opened)
	ctx := t.Context()

	inspecting, err := sessions.Create(ctx, library.NewSession{
		SourcePath: "/downloads/a", Origin: library.ImportOriginManual, Threshold: 0.9, StartedAt: 100,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	failed, err := sessions.Create(ctx, library.NewSession{
		SourcePath: "/downloads/b", Origin: library.ImportOriginManual, Threshold: 0.9, StartedAt: 200,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := sessions.Finish(ctx, failed, library.ImportFailed, 300, "boom"); err != nil {
		t.Fatalf("Finish: %v", err)
	}

	all, err := sessions.List(ctx, "", false)
	if err != nil {
		t.Fatalf("List(\"\"): %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("len(all) = %d, want 2", len(all))
	}
	// Newest first (started_at DESC).
	if all[0].ID != failed || all[1].ID != inspecting {
		t.Errorf("order = [%d, %d], want [%d, %d] (newest first)", all[0].ID, all[1].ID, failed, inspecting)
	}

	onlyFailed, err := sessions.List(ctx, library.ImportFailed, false)
	if err != nil {
		t.Fatalf("List(FAILED): %v", err)
	}
	if len(onlyFailed) != 1 || onlyFailed[0].ID != failed {
		t.Errorf("List(FAILED) = %+v, want just session %d", onlyFailed, failed)
	}
}

func TestImportSessions_RequestCancelOnlyFromInspecting(t *testing.T) {
	opened, _ := newLibrary(t)
	sessions := library.NewImportSessions(opened)
	ctx := t.Context()

	id, err := sessions.Create(ctx, library.NewSession{
		SourcePath: "/downloads/a", Origin: library.ImportOriginManual, Threshold: 0.9, StartedAt: 100,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if err := sessions.RequestCancel(ctx, id); err != nil {
		t.Fatalf("RequestCancel: %v", err)
	}
	got, err := sessions.Get(ctx, id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.State != library.ImportCancelling {
		t.Errorf("State = %q, want %q", got.State, library.ImportCancelling)
	}

	// Already CANCELLING: a second request is refused, not a silent no-op.
	if err := sessions.RequestCancel(ctx, id); !errors.Is(err, library.ErrSessionNotCancellable) {
		t.Errorf("second RequestCancel = %v, want ErrSessionNotCancellable", err)
	}
}

func TestImportSessions_RequestCancelRefusesATerminalSession(t *testing.T) {
	opened, _ := newLibrary(t)
	sessions := library.NewImportSessions(opened)
	ctx := t.Context()

	id, err := sessions.Create(ctx, library.NewSession{
		SourcePath: "/downloads/a", Origin: library.ImportOriginManual, Threshold: 0.9, StartedAt: 100,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := sessions.Finish(ctx, id, library.ImportDone, 200, ""); err != nil {
		t.Fatalf("Finish: %v", err)
	}

	if err := sessions.RequestCancel(ctx, id); !errors.Is(err, library.ErrSessionNotCancellable) {
		t.Errorf("RequestCancel on a DONE session = %v, want ErrSessionNotCancellable", err)
	}
}

func TestImportSessions_RecomputeCountsIncludesSkippedAndFailed(t *testing.T) {
	opened, _ := newLibrary(t)
	sessions := library.NewImportSessions(opened)
	ctx := t.Context()

	id, err := sessions.Create(ctx, library.NewSession{
		SourcePath: "/downloads/a", Origin: library.ImportOriginManual, Threshold: 0.9, StartedAt: 100,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	ids, err := sessions.AddUnits(ctx, id, []library.NewUnit{
		{RelPath: "commit", Shape: library.UnitSingle, FileCount: 1, Bytes: 10, EvidenceJSON: "{}"},
		{RelPath: "skip", Shape: library.UnitSingle, FileCount: 1, Bytes: 20, EvidenceJSON: "{}"},
		{RelPath: "failed", Shape: library.UnitSingle, FileCount: 1, Bytes: 30, EvidenceJSON: "{}"},
	})
	if err != nil {
		t.Fatalf("AddUnits: %v", err)
	}
	decisions := make([]library.UnitDecision, 3)
	work := createWork(t, opened, "music", "Committed").ID
	for i, decision := range []string{library.UnitCommit, library.UnitSkip, library.UnitFailed} {
		decisions[i] = library.UnitDecision{UnitID: ids[i], Decision: decision, Confidence: 0.5}
	}
	decisions[0].WorkID = &work
	if err := sessions.SetUnitDecisions(ctx, id, decisions); err != nil {
		t.Fatalf("SetUnitDecisions: %v", err)
	}

	got, err := sessions.Get(ctx, id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.UnitsCommitted != 1 || got.UnitsSkipped != 1 || got.UnitsFailed != 1 || got.UnitsTotal != 3 {
		t.Errorf("counts = total %d, committed %d, skipped %d, failed %d, want 3/1/1/1",
			got.UnitsTotal, got.UnitsCommitted, got.UnitsSkipped, got.UnitsFailed)
	}
}

func TestImportSessions_SetCategoryFromNone(t *testing.T) {
	opened, _ := newLibrary(t)
	sessions := library.NewImportSessions(opened)
	ctx := t.Context()

	id, err := sessions.Create(ctx, library.NewSession{
		SourcePath: "/downloads/a", Origin: library.ImportOriginManual, Threshold: 0.9, StartedAt: 100,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := sessions.SetCategory(ctx, id, 7); err != nil {
		t.Fatalf("SetCategory: %v", err)
	}
	got, err := sessions.Get(ctx, id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.CategoryID == nil || *got.CategoryID != 7 {
		t.Errorf("CategoryID = %v, want 7", got.CategoryID)
	}
}

// Calling SetCategory again with the *same* category is deliberately not an
// error -- it is how a caller retries ManualCommitter.PlaceUnplaced after a
// transient placement failure (notes.md: a root folder's capacity not probed
// yet is exactly this shape, found live-verifying todo 4.9's UI half).
func TestImportSessions_SetCategoryIsIdempotentForTheSameCategory(t *testing.T) {
	opened, _ := newLibrary(t)
	sessions := library.NewImportSessions(opened)
	ctx := t.Context()

	id, err := sessions.Create(ctx, library.NewSession{
		SourcePath: "/downloads/a", Origin: library.ImportOriginManual, Threshold: 0.9, StartedAt: 100,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := sessions.SetCategory(ctx, id, 7); err != nil {
		t.Fatalf("first SetCategory: %v", err)
	}
	if err := sessions.SetCategory(ctx, id, 7); err != nil {
		t.Errorf("second SetCategory with the same category = %v, want nil", err)
	}
}

func TestImportSessions_SetCategoryRefusesADifferentCategory(t *testing.T) {
	opened, _ := newLibrary(t)
	sessions := library.NewImportSessions(opened)
	ctx := t.Context()

	id, err := sessions.Create(ctx, library.NewSession{
		SourcePath: "/downloads/a", Origin: library.ImportOriginManual, Threshold: 0.9, StartedAt: 100,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := sessions.SetCategory(ctx, id, 7); err != nil {
		t.Fatalf("first SetCategory: %v", err)
	}
	err = sessions.SetCategory(ctx, id, 8)
	if !errors.Is(err, library.ErrSessionCategoryAlreadySet) {
		t.Errorf("err = %v, want ErrSessionCategoryAlreadySet", err)
	}
	got, getErr := sessions.Get(ctx, id)
	if getErr != nil {
		t.Fatalf("Get: %v", getErr)
	}
	if got.CategoryID == nil || *got.CategoryID != 7 {
		t.Errorf("CategoryID = %v, want unchanged at 7", got.CategoryID)
	}
}

func TestImportSessions_DismissHidesAFinishedSessionOnly(t *testing.T) {
	opened, _ := newLibrary(t)
	sessions := library.NewImportSessions(opened)
	ctx := t.Context()

	running, err := sessions.Create(ctx, library.NewSession{
		SourcePath: "/downloads/a", Origin: library.ImportOriginManual, Threshold: 0.9, StartedAt: 100,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	done, err := sessions.Create(ctx, library.NewSession{
		SourcePath: "/downloads/b", Origin: library.ImportOriginManual, Threshold: 0.9, StartedAt: 200,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := sessions.Finish(ctx, done, library.ImportDone, 300, ""); err != nil {
		t.Fatalf("Finish: %v", err)
	}

	if err := sessions.Dismiss(ctx, running, 400); !errors.Is(err, library.ErrSessionNotDismissable) {
		t.Errorf("Dismiss(running) = %v, want ErrSessionNotDismissable", err)
	}
	if err := sessions.Dismiss(ctx, done, 400); err != nil {
		t.Fatalf("Dismiss: %v", err)
	}
	if err := sessions.Dismiss(ctx, done, 500); !errors.Is(err, library.ErrSessionNotDismissable) {
		t.Errorf("Dismiss twice = %v, want ErrSessionNotDismissable", err)
	}

	shown, err := sessions.List(ctx, "", false)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(shown) != 1 || shown[0].ID != running {
		t.Errorf("List = %+v, want only the still-running session %d", shown, running)
	}

	all, err := sessions.List(ctx, "", true)
	if err != nil {
		t.Fatalf("List(include dismissed): %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("len(all) = %d, want both sessions", len(all))
	}
	// The row is hidden, never deleted: a revert still reaches it by id.
	dismissed, err := sessions.Get(ctx, done)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if dismissed.DismissedAt == nil || *dismissed.DismissedAt != 400 {
		t.Errorf("DismissedAt = %v, want 400", dismissed.DismissedAt)
	}
}

func TestImportSessions_ListPagePagesByCursorWithAnIDTieBreakAndFiltersAttention(t *testing.T) {
	opened, _ := newLibrary(t)
	sessions := library.NewImportSessions(opened)
	ctx := t.Context()
	const now = 1_000_000
	create := func(origin string, startedAt int64) int64 {
		id, err := sessions.Create(ctx, library.NewSession{SourcePath: "/downloads/x", Origin: origin, Threshold: 0.9, StartedAt: startedAt})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	finish := func(id int64, state string) {
		if err := sessions.Finish(ctx, id, state, now, ""); err != nil {
			t.Fatal(err)
		}
	}
	oldDone := create(library.ImportOriginAcquisition, 10)
	finish(oldDone, library.ImportDone)
	failed := create(library.ImportOriginAcquisition, 20)
	finish(failed, library.ImportFailed)
	tieA := create(library.ImportOriginAcquisition, 30)
	finish(tieA, library.ImportDone)
	tieB := create(library.ImportOriginAcquisition, 30)
	finish(tieB, library.ImportDone)
	recentManual := create(library.ImportOriginManual, now-100)
	finish(recentManual, library.ImportDone)
	running := create(library.ImportOriginWatched, 40)

	first, err := sessions.ListPage(ctx, library.SessionPage{Limit: 3})
	if err != nil {
		t.Fatal(err)
	}
	got := func(rows []library.Session) []int64 {
		ids := make([]int64, len(rows))
		for i, row := range rows {
			ids[i] = row.ID
		}
		return ids
	}
	if want := []int64{recentManual, running, tieB}; !slices.Equal(got(first), want) {
		t.Fatalf("first page = %v, want %v", got(first), want)
	}
	last := first[len(first)-1]
	second, err := sessions.ListPage(ctx, library.SessionPage{Limit: 3, HasCursor: true, BeforeStartedAt: last.StartedAt, BeforeID: last.ID})
	if err != nil {
		t.Fatal(err)
	}
	if want := []int64{tieA, failed, oldDone}; !slices.Equal(got(second), want) {
		t.Errorf("second page = %v, want %v (the tie on started_at broken by id)", got(second), want)
	}

	attention, err := sessions.ListPage(ctx, library.SessionPage{Limit: 50, Attention: true, RecentSince: now - 1000})
	if err != nil {
		t.Fatal(err)
	}
	if want := []int64{recentManual, running, failed}; !slices.Equal(got(attention), want) {
		t.Errorf("attention = %v, want the recent manual import, the running one and the failed one", got(attention))
	}
}

func TestImportSessions_DeleteOldSessionsKeepsWhatStillMatters(t *testing.T) {
	opened, _ := newLibrary(t)
	sessions := library.NewImportSessions(opened)
	ctx := t.Context()
	create := func(finish string, units ...library.NewUnit) int64 {
		id, err := sessions.Create(ctx, library.NewSession{SourcePath: "/downloads/x", Origin: library.ImportOriginAcquisition, Threshold: 0.9, StartedAt: 1})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := sessions.AddUnits(ctx, id, units); err != nil {
			t.Fatal(err)
		}
		if err := sessions.Finish(ctx, id, finish, 100, ""); err != nil {
			t.Fatal(err)
		}
		return id
	}
	unit := library.NewUnit{RelPath: ".", Shape: library.UnitSet, FileCount: 1, EvidenceJSON: "{}"}
	skipped := create(library.ImportDone)
	failed := create(library.ImportFailed)
	held := create(library.ImportDone, unit) // AddUnits records a unit as QUEUE

	deleted, err := sessions.DeleteOldSessions(ctx, 1000, 200)
	if err != nil || deleted != 2 {
		t.Fatalf("deleted %d, %v; want the two sessions that placed and held nothing", deleted, err)
	}
	for id, wantGone := range map[int64]bool{skipped: true, failed: true, held: false} {
		_, err := sessions.Get(ctx, id)
		if gone := err != nil; gone != wantGone {
			t.Errorf("session %d gone = %v, want %v", id, gone, wantGone)
		}
	}
	if deleted, err := sessions.DeleteOldSessions(ctx, 50, 200); err != nil || deleted != 0 {
		t.Errorf("a window before the finish deleted %d, %v; want none", deleted, err)
	}
}

func TestImportSessions_DismissFinishedHidesEveryBatchButNotWhatIsRunningOrHeld(t *testing.T) {
	opened, _ := newLibrary(t)
	sessions := library.NewImportSessions(opened)
	ctx := t.Context()
	create := func(finished bool) int64 {
		id, err := sessions.Create(ctx, library.NewSession{SourcePath: "/downloads/x", Origin: library.ImportOriginManual, Threshold: 0.9, StartedAt: 100})
		if err != nil {
			t.Fatal(err)
		}
		if finished {
			if err := sessions.Finish(ctx, id, library.ImportDone, 300, ""); err != nil {
				t.Fatal(err)
			}
		}
		return id
	}
	running := create(false)
	held := create(true)
	for range 450 {
		create(true)
	}
	err := opened.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE import_session SET units_queued = 2 WHERE id = ?`, held)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	count, err := sessions.DismissFinished(ctx, 400)
	if err != nil || count != 450 {
		t.Fatalf("DismissFinished = %d, %v; want 450 across three batches", count, err)
	}
	shown, err := sessions.List(ctx, "", false)
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for _, session := range shown {
		ids = append(ids, session.ID)
	}
	slices.Sort(ids)
	if !slices.Equal(ids, []int64{running, held}) {
		t.Errorf("still shown = %v, want the running session %d and the one holding units %d", ids, running, held)
	}
}

// What a revert, a pack or a running import still needs is not history; a reverted session is, even with its placements.
func TestImportSessions_DeleteOldSessionsLeavesPlacedPackedAndRunningOnes(t *testing.T) {
	opened, _ := newLibrary(t)
	sessions := library.NewImportSessions(opened)
	packs := library.NewPacks(opened)
	ctx := t.Context()
	placedIn := func(finish string) int64 {
		session, units := seedSessionWithUnits(t, sessions, 1)
		work := createWork(t, opened, "music", "Fake Album "+finish).ID
		if err := sessions.SetUnitDecisions(ctx, session, []library.UnitDecision{{UnitID: units[0], Decision: library.UnitCommit, Confidence: 1, WorkID: &work}}); err != nil {
			t.Fatal(err)
		}
		if err := sessions.Finish(ctx, session, finish, 100, ""); err != nil {
			t.Fatal(err)
		}
		return session
	}
	placed, reverted := placedIn(library.ImportDone), placedIn(library.ImportReverted)

	// A pack's members are skipped units here, so only the pack itself keeps its sessions.
	skippedIn := func(finish string) (int64, int64) {
		session, units := seedSessionWithUnits(t, sessions, 1)
		if err := sessions.SetUnitDecisions(ctx, session, []library.UnitDecision{{UnitID: units[0], Decision: library.UnitSkip}}); err != nil {
			t.Fatal(err)
		}
		if err := sessions.Finish(ctx, session, finish, 100, ""); err != nil {
			t.Fatal(err)
		}
		return session, units[0]
	}
	packSession, _ := skippedIn(library.ImportDone)
	memberSession, memberUnit := skippedIn(library.ImportDone)
	cancelling, _ := skippedIn(library.ImportCancelling)
	if _, err := packs.Create(ctx, library.PackDiscography, library.PackDetectedFromStructureAndTitle, 0.85, "pack", packSession, 200,
		[]library.NewPackItem{{ImportUnitID: memberUnit, State: library.PackItemQueued}}); err != nil {
		t.Fatal(err)
	}

	if deleted, err := sessions.DeleteOldSessions(ctx, 1000, 200); err != nil || deleted != 1 {
		t.Fatalf("deleted %d, %v; want only the reverted session", deleted, err)
	}
	for id, wantGone := range map[int64]bool{placed: false, reverted: true, cancelling: false, packSession: false, memberSession: false} {
		_, err := sessions.Get(ctx, id)
		if gone := err != nil; gone != wantGone {
			t.Errorf("session %d gone = %v, want %v", id, gone, wantGone)
		}
	}
}

// A session that placed files is kept while one of them is in the library, and goes once every one has left.
func TestImportSessions_DeleteOldSessionsKeepsASessionWhoseFileIsStillInTheLibrary(t *testing.T) {
	opened, _ := newLibrary(t)
	sessions := library.NewImportSessions(opened)
	physical := library.NewPhysical(opened)
	ctx := t.Context()
	registered, err := physical.RegisterBatch(ctx, 1, []library.PhysicalFile{
		{RelPath: "Album/01.flac", SizeBytes: 10, QuickHash: "h1", FirstSeenAt: time.Unix(0, 0)},
		{RelPath: "Album/02.flac", SizeBytes: 20, QuickHash: "h2", FirstSeenAt: time.Unix(0, 0)},
	})
	if err != nil {
		t.Fatalf("RegisterBatch: %v", err)
	}
	placedFile := func(file library.RegisteredFile) int64 {
		session, units := seedSessionWithUnits(t, sessions, 1)
		work := createWork(t, opened, "music", fmt.Sprintf("Fake Album %d", file.MediaObjectID)).ID
		if err := sessions.SetUnitDecisions(ctx, session, []library.UnitDecision{{UnitID: units[0], Decision: library.UnitCommit, Confidence: 1, WorkID: &work}}); err != nil {
			t.Fatal(err)
		}
		if err := sessions.RecordPlacement(ctx, units[0], library.Placement{WorkID: work, MediaObjectIDs: []int64{file.MediaObjectID}}); err != nil {
			t.Fatal(err)
		}
		if err := sessions.Finish(ctx, session, library.ImportDone, 100, ""); err != nil {
			t.Fatal(err)
		}
		return session
	}
	stays, leaves := placedFile(registered[0]), placedFile(registered[1])
	if _, err := opened.WriteDB().ExecContext(ctx, `UPDATE library_path SET missing_since = 5 WHERE media_object_id = ?`, registered[1].MediaObjectID); err != nil {
		t.Fatal(err)
	}
	if deleted, err := sessions.DeleteOldSessions(ctx, 1000, 200); err != nil || deleted != 1 {
		t.Fatalf("deleted %d, %v; want only the session whose file left the library", deleted, err)
	}
	for id, wantGone := range map[int64]bool{stays: false, leaves: true} {
		if _, err := sessions.Get(ctx, id); (err != nil) != wantGone {
			t.Errorf("session %d gone = %v, want %v", id, err != nil, wantGone)
		}
	}
}

func TestImportSessions_UnplacedCommitCountsAsWaiting(t *testing.T) {
	opened, _ := newLibrary(t)
	sessions := library.NewImportSessions(opened)
	ctx := t.Context()

	id, err := sessions.Create(ctx, library.NewSession{
		SourcePath: "/downloads/waits", Origin: library.ImportOriginManual, Threshold: 0.9, StartedAt: 100,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := sessions.AddUnits(ctx, id, []library.NewUnit{
		{RelPath: "Placed", Shape: library.UnitSet, FileCount: 1, Bytes: 1000, EvidenceJSON: "{}"},
		{RelPath: "Waits", Shape: library.UnitSet, FileCount: 1, Bytes: 800, EvidenceJSON: "{}"},
	}); err != nil {
		t.Fatalf("AddUnits: %v", err)
	}
	units, err := sessions.ListUnits(ctx, id)
	if err != nil {
		t.Fatalf("ListUnits: %v", err)
	}
	work := createWork(t, opened, "music", "Placed").ID
	if err := sessions.SetUnitDecisions(ctx, id, []library.UnitDecision{
		{UnitID: units[0].ID, Decision: library.UnitCommit, Confidence: 1, WorkID: &work},
		{UnitID: units[1].ID, Decision: library.UnitCommit, Confidence: 1},
	}); err != nil {
		t.Fatalf("SetUnitDecisions: %v", err)
	}
	got, err := sessions.Get(ctx, id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.UnitsCommitted != 1 || got.UnitsWaiting != 1 || got.BytesImported != 1000 {
		t.Errorf("committed/waiting/bytes = %d/%d/%d, want 1/1/1000", got.UnitsCommitted, got.UnitsWaiting, got.BytesImported)
	}
}

// A session without a library of its own says where its units went, and how many still need one.
func TestImportSessions_LibrariesOfASessionWithoutOne(t *testing.T) {
	opened, _ := newLibrary(t)
	sessions := library.NewImportSessions(opened)
	session, err := sessions.Create(t.Context(), library.NewSession{SourcePath: "/downloads", Origin: "manual", Threshold: 0.9, StartedAt: 1})
	if err != nil {
		t.Fatal(err)
	}
	routed, other := int64(4), int64(7)
	ids, err := sessions.AddUnits(t.Context(), session, []library.NewUnit{
		{RelPath: "a", Shape: "SINGLE", CategoryID: &routed}, {RelPath: "b", Shape: "SINGLE", CategoryID: &other},
		{RelPath: "c", Shape: "SINGLE"}, {RelPath: "d", Shape: "SINGLE"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := sessions.SetUnitDecisions(t.Context(), session, []library.UnitDecision{{UnitID: ids[3], Decision: library.UnitSkip}}); err != nil {
		t.Fatal(err)
	}
	got, err := sessions.Libraries(t.Context(), []int64{session})
	if want := (library.SessionLibraries{LibraryIDs: []int64{routed, other}, Unassigned: 1}); err != nil || !reflect.DeepEqual(got[session], want) {
		t.Errorf("libraries = %+v, %v; want %+v", got[session], err, want)
	}
}
