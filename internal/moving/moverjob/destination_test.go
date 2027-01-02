package moverjob_test

import (
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/moving/mover"
)

// planned records a one-file job from root 1 to a root, as a planner would.
func (f *fixture) planned(t *testing.T, objectID, destRoot int64, destination string, keepSource bool, companions ...library.MoveCompanion) int64 {
	t.Helper()
	moveJobs := library.NewMoveJobs(f.store)
	jobID, err := moveJobs.Create(t.Context(), library.NewMoveJob{Reason: string(mover.ReasonRename), FilesTotal: 1, BytesTotal: 7, PlanJSON: "{}", CreatedAt: f.clock.Now().Unix()})
	if err != nil {
		t.Fatal(err)
	}
	if err := moveJobs.AddItems(t.Context(), jobID, []library.NewMoveItem{{
		MediaObjectID: objectID, DestRootID: destRoot, DestRelPath: destination, Bytes: 7, KeepSource: keepSource, Companions: companions,
	}}); err != nil {
		t.Fatal(err)
	}
	return jobID
}

func (f *fixture) item(t *testing.T, jobID int64) library.Item {
	t.Helper()
	items, err := library.NewMoveJobs(f.store).ListItems(t.Context(), jobID)
	if err != nil || len(items) != 1 {
		t.Fatalf("ListItems = %+v, %v", items, err)
	}
	return items[0]
}

func TestJob_ATakenNameGetsTheNextFreeNumberAndNothingIsOverwritten(t *testing.T) {
	roots := fakeRoots{1: {Path: "/root1", FSID: "fs-a"}, 2: {Path: "/root2", FSID: "fs-b"}}
	for name, tc := range map[string]struct {
		destRoot   int64
		base       string
		keepSource bool
	}{"rename": {1, "/root1", false}, "across disks": {2, "/root2", false}, "copy": {2, "/root2", true}} {
		t.Run(name, func(t *testing.T) {
			fx := newFixture(t)
			fx.writeFile(t, "/root1/Old/ep.mkv", "episode")
			fx.writeFile(t, "/root1/Old/ep.en.srt", "subtitle")
			fx.writeFile(t, tc.base+"/New/ep - Pilot.mkv", "another")
			fx.writeFile(t, tc.base+"/New/ep - Pilot (1).mkv", "a third one")
			objectID := fx.registerObject(t, 1, "Old/ep.mkv", "episode")
			jobID := fx.planned(t, objectID, tc.destRoot, "New/ep - Pilot.mkv", tc.keepSource,
				library.MoveCompanion{SourceRelPath: "Old/ep.en.srt", DestRelPath: "New/ep - Pilot.en.srt"})
			if err := fx.run(t, fx.job(roots), jobID); err != nil {
				t.Fatal(err)
			}
			if item := fx.item(t, jobID); item.State != library.MoveItemDone || item.DestRelPath != "New/ep - Pilot (2).mkv" {
				t.Fatalf("item = %+v, want done at the second number", item)
			}
			for path, want := range map[string]string{
				"/New/ep - Pilot.mkv": "another", "/New/ep - Pilot (1).mkv": "a third one",
				"/New/ep - Pilot (2).mkv": "episode", "/New/ep - Pilot (2).en.srt": "subtitle",
			} {
				if got := fx.readFile(t, tc.base+path); got != want {
					t.Errorf("%s holds %q, want %q", path, got, want)
				}
			}
			if fx.exists("/root1/Old/ep.mkv") != tc.keepSource {
				t.Errorf("source there = %v, want %v", fx.exists("/root1/Old/ep.mkv"), tc.keepSource)
			}
			paths, err := library.NewPhysical(fx.store).PathsForObject(t.Context(), objectID)
			if err != nil {
				t.Fatal(err)
			}
			recorded := false
			for _, one := range paths {
				recorded = recorded || one.RootFolderID == tc.destRoot && one.RelPath == "New/ep - Pilot (2).mkv"
			}
			if !recorded {
				t.Errorf("paths = %+v, want the numbered name recorded", paths)
			}
		})
	}
}

// A file already at a numbered name stays there while its own name is held, also when a job asks for that name again.
func TestJob_ANumberedFileIsNotNumberedAgain(t *testing.T) {
	fx := newFixture(t)
	fx.writeFile(t, "/root1/New/ep (1).mkv", "episode")
	fx.writeFile(t, "/root1/New/ep.mkv", "another")
	objectID := fx.registerObject(t, 1, "New/ep (1).mkv", "episode")
	jobID := fx.planned(t, objectID, 1, "New/ep.mkv", false)
	if err := fx.run(t, fx.job(fakeRoots{1: {Path: "/root1", FSID: "fs-a"}}), jobID); err != nil {
		t.Fatal(err)
	}
	if item := fx.item(t, jobID); item.State != library.MoveItemDone || item.DestRelPath != "New/ep (1).mkv" {
		t.Fatalf("item = %+v, want done where it is", item)
	}
	if !fx.exists("/root1/New/ep (1).mkv") || fx.exists("/root1/New/ep (2).mkv") {
		t.Error("the numbered file was moved again")
	}
}

func TestJob_ASourceThatIsGoneSaysSo(t *testing.T) {
	roots := fakeRoots{1: {Path: "/root1", FSID: "fs-a"}, 2: {Path: "/root2", FSID: "fs-b"}}
	for name, keepSource := range map[string]bool{"move": false, "copy": true} {
		t.Run(name, func(t *testing.T) {
			fx := newFixture(t)
			fx.writeFile(t, "/root1/Old/ep - The Title.mkv", "episode")
			fx.writeFile(t, "/root2/New/ep.mkv", "another file")
			objectID := fx.registerObject(t, 1, "Old/ep - TBA.mkv", "episode")
			jobID := fx.planned(t, objectID, 2, "New/ep.mkv", keepSource)
			if err := fx.run(t, fx.job(roots), jobID); err != nil {
				t.Fatal(err)
			}
			item := fx.item(t, jobID)
			if item.State != library.MoveItemFailed || !strings.Contains(item.Error, "is gone") || strings.Contains(item.Error, "occupied") {
				t.Errorf("item = %+v, want it failed because the source is gone", item)
			}
			if got := fx.readFile(t, "/root2/New/ep.mkv"); got != "another file" || fx.exists("/root2/New/ep (1).mkv") {
				t.Errorf("destination touched: %q", got)
			}
		})
	}
}
