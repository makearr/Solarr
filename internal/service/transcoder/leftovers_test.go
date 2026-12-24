package transcoder_test

import (
	"context"
	"errors"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/transcode"
	"github.com/makearr/Solarr/internal/service/transcoder"
)

// renameFailing refuses to move anything to one path.
type renameFailing struct {
	fsx.FS
	target string
}

func (r renameFailing) Rename(from, to string) error {
	if to == r.target {
		return errors.New("input/output error")
	}
	return r.FS.Rename(from, to)
}

func TestRunFile_AReplaceThatFailsAfterTheOriginalLeftIsFinishedByTheNextDispatch(t *testing.T) {
	p := musicPipeline(t)
	if err := p.svc.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	p.items.items[1].State = library.TranscodeRunning
	p.outputs(t, []int{800_000}, m4aResult)
	p.svc.FS = renameFailing{FS: p.fs, target: "/lib/Album/t1.m4a"}
	if err := p.run(t, 1); err != nil {
		t.Fatal(err)
	}
	if item := p.item(1); item.State != library.TranscodeRunning || item.ReplaceStage != "placing" || item.Attempts != 0 || !p.exists(workFile) {
		t.Fatalf("item = %+v, result on disk %v; want it still running with its journal and the result kept", item, p.exists(workFile))
	}
	p.svc.FS = p.fs
	if err := p.svc.Dispatch(t.Context()); err != nil {
		t.Fatal(err)
	}
	if item := p.item(1); item.State != library.TranscodeDone || item.ReplaceStage != "" {
		t.Errorf("item = %+v, want done with a clear journal", item)
	}
	libraryHoldsOneFile(t, p, "Album/t1.m4a")
}

func TestDispatch_AReplaceOnAnOfflineRootWaitsForItAndKeepsItsResult(t *testing.T) {
	p := crashed(t, "placing", true, true, false)
	offline := memRoot
	offline.Online = false
	p.settings.roots = []settings.RootFolder{offline}
	if err := p.svc.Dispatch(t.Context()); err != nil {
		t.Fatal(err)
	}
	if item := p.item(1); item.State != library.TranscodeRunning || item.ReplaceStage != "placing" || !p.exists(workFile) {
		t.Fatalf("item = %+v, result on disk %v; want both untouched while the root is offline", item, p.exists(workFile))
	}
	p.settings.roots = nil
	if err := p.svc.Dispatch(t.Context()); err != nil {
		t.Fatal(err)
	}
	if item := p.item(1); item.State != library.TranscodeDone {
		t.Errorf("item = %+v, want done once the root is back", item)
	}
	libraryHoldsOneFile(t, p, "Album/t1.m4a")
}

func TestReconcile_AFailedLookAtTheOriginalSettlesNothing(t *testing.T) {
	p := crashed(t, "recycling", false, true, false)
	p.svc.FS = lstatFailing{FS: p.fs, path: "/lib/Album/t1.flac"}
	if err := p.svc.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	if item := p.item(1); item.State != library.TranscodeRunning || item.ReplaceStage != "recycling" || !p.exists(workFile) {
		t.Errorf("item = %+v; want the journal kept, because a failed look proves nothing", item)
	}
}

func TestReconcile_AFileAtTheResultsPlaceIsNeverReplaced(t *testing.T) {
	p := crashed(t, "placing", true, true, false)
	p.writeFile(t, "/lib/Album/t1.m4a", 123)
	if err := p.svc.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	info, err := p.fs.Stat("/lib/Album/t1.m4a")
	if err != nil || info.Size != 123 || !p.exists(workFile) || p.item(1).State != library.TranscodeRunning {
		t.Errorf("file there = %+v, %v, item %+v; want the stranger and the result both kept", info, err, p.item(1))
	}
}

func TestReconcile_APurgedOriginalDoesNotKeepTheResultOut(t *testing.T) {
	p := crashed(t, "placing", true, true, false)
	if err := p.bin.Purge(t.Context(), 1); err != nil {
		t.Fatal(err)
	}
	if err := p.svc.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	if item := p.item(1); item.State != library.TranscodeDone {
		t.Errorf("item = %+v, want done", item)
	}
	libraryHoldsOneFile(t, p, "Album/t1.m4a")
}

func TestDispatch_WithTheMasterSwitchOffAForcedRunARestartCutShortIsQueuedAgain(t *testing.T) {
	p := musicPipeline(t)
	p.add(t, 2, "Album/t2.flac", "audio", flacTrack(), 3_000_000)
	p.items.items[1].OverrideJSON = `{"force":true}`
	p.settings.global.Enabled = false
	if err := p.svc.Dispatch(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := fileJobs(p.queue); len(got) != 1 || got[0] != "transcode:1" || p.item(1).State != library.TranscodeRunning {
		t.Errorf("file jobs %v, item %+v; want the forced file queued again", got, p.item(1))
	}
	if item := p.item(2); item.State != library.TranscodeNeeded || !item.Interrupted {
		t.Errorf("item 2 = %+v, want it back to waiting", item)
	}
}

func TestReconcile_LeavesTheConversionThisProcessRunsAlone(t *testing.T) {
	p := musicPipeline(t)
	p.outputs(t, []int{800_000}, m4aResult)
	encode := p.starter.Next
	p.starter.Next = func(args []string) transcode.FakeRun {
		run := encode(args)
		if err := p.svc.Reconcile(context.Background()); err != nil {
			t.Error(err)
		}
		return run
	}
	if err := p.run(t, 1); err != nil {
		t.Fatal(err)
	}
	if item := p.item(1); item.State != library.TranscodeDone {
		t.Errorf("item = %+v, want the running conversion finished", item)
	}
}

func TestRunFile_AJobThatOutlivedARestartFinishesItsReplaceInsteadOfConverting(t *testing.T) {
	p := crashed(t, "placing", true, true, false)
	if err := p.run(t, 1); err != nil {
		t.Fatal(err)
	}
	if item := p.item(1); item.State != library.TranscodeDone {
		t.Errorf("item = %+v, want done", item)
	}
	libraryHoldsOneFile(t, p, "Album/t1.m4a")
}

func TestRestore_AFailedBinReadIsNotAnOriginalThatIsGone(t *testing.T) {
	p := converted(t)
	p.bin.getErr = errors.New("database busy")
	if err := p.svc.Restore(t.Context(), 1); err == nil || errors.Is(err, transcoder.ErrOriginalGone) {
		t.Errorf("Restore = %v, want the read error itself", err)
	}
}

func TestRestore_ARestoreThatStoppedHalfWayIsFinishedByTheNextDispatch(t *testing.T) {
	p := converted(t)
	if err := p.svc.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	p.svc.FS = lstatFailing{FS: p.fs, path: "/lib/Album/t1.m4a"}
	if err := p.svc.Restore(t.Context(), 1); err == nil {
		t.Fatal("Restore hid the failed look")
	}
	p.svc.FS = p.fs
	// The bin took the converted file before the stop, so only the original's way back is left.
	if _, err := p.bin.Put(t.Context(), library.PutRequest{RootPath: "/lib", OriginalPath: "/lib/Album/t1.m4a"}); err != nil {
		t.Fatal(err)
	}
	if err := p.svc.Dispatch(t.Context()); err != nil {
		t.Fatal(err)
	}
	if item := p.item(1); item.State != library.TranscodeNotNeeded || item.ReplaceStage != "" {
		t.Errorf("item = %+v, want the restore finished", item)
	}
	libraryHoldsOneFile(t, p, "Album/t1.flac")
}
