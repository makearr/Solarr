package moverjob_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/moving/mover"
	"github.com/makearr/Solarr/internal/moving/moverjob"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

var oneRoot = fakeRoots{1: {Path: "/root1", FSID: "fs-a"}}

// renameSet is files on one root and the name each is to get, every file with a subtitle that has to follow it.
type renameSet struct {
	from, to []string
	content  []string
}

func episodePath(number int) string { return fmt.Sprintf("Show/Show - S01E%02d", number) }

// renumbered gives file i, now at episode i+1, the episode to[i]; contents are all of one size.
func renumbered(to ...int) renameSet {
	var set renameSet
	for index, episode := range to {
		set.from = append(set.from, episodePath(index+1))
		set.to = append(set.to, episodePath(episode))
		set.content = append(set.content, fmt.Sprintf("content %d", index+1))
	}
	return set
}

func (f *fixture) planRenames(t *testing.T, set renameSet) (int64, []int64) {
	t.Helper()
	var moves []mover.PlannedMove
	var objects []int64
	for index := range set.from {
		f.writeFile(t, "/root1/"+set.from[index]+".mkv", set.content[index])
		f.writeFile(t, "/root1/"+set.from[index]+".srt", "subtitle "+set.content[index])
		object := f.registerObject(t, 1, set.from[index]+".mkv", set.content[index])
		objects = append(objects, object)
		moves = append(moves, mover.PlannedMove{
			MediaObjectID: object, SourceRootFolderID: 1, SourceRelPath: set.from[index] + ".mkv", DestRootFolderID: 1,
			DestRelPath: set.to[index] + ".mkv", SizeBytes: int64(len(set.content[index])), SameFilesystem: true,
			Companions: []mover.Companion{{SourceRelPath: set.from[index] + ".srt", DestRelPath: set.to[index] + ".srt"}},
		})
	}
	jobID, err := moverjob.Record(t.Context(), library.NewMoveJobs(f.store),
		library.NewMoveJob{Reason: string(mover.ReasonRename), CreatedAt: f.clock.Now().Unix()}, mover.MovePlan{Moves: moves}, false)
	if err != nil {
		t.Fatalf("Record: %v", err)
	}
	return jobID, objects
}

// renamed checks that every file and its subtitle are under their new names, the library says so and nothing else is left.
func (f *fixture) renamed(t *testing.T, label string, set renameSet, jobID int64, objects []int64) {
	t.Helper()
	var want, got []string
	physical := library.NewPhysical(f.store)
	for index, object := range objects {
		want = append(want, set.to[index]+".mkv = "+set.content[index], set.to[index]+".srt = subtitle "+set.content[index])
		paths, err := physical.PathsForObject(t.Context(), object)
		if err != nil || len(paths) != 1 || paths[0].RelPath != set.to[index]+".mkv" {
			t.Errorf("%s: paths of file %d = %+v, %v; want %s", label, index+1, paths, err, set.to[index])
		}
		for _, extension := range []string{".mkv", ".srt"} {
			if path := set.to[index] + extension; f.exists("/root1/" + path) {
				got = append(got, path+" = "+f.readFile(t, "/root1/"+path))
			}
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s: files = %v, want %v", label, got, want)
	}
	entries, err := f.fsys.ReadDir("/root1/Show")
	if err != nil || len(entries) != 2*len(objects) {
		t.Errorf("%s: %d entries left in the folder, want %d (%v)", label, len(entries), 2*len(objects), err)
	}
	items, err := library.NewMoveJobs(f.store).ListItems(t.Context(), jobID)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		if item.State != library.MoveItemDone {
			t.Errorf("%s: item %d is %s: %s", label, item.MediaObjectID, item.State, item.Error)
		}
	}
}

func TestJob_RenamesFilesThatTakeEachOthersNames(t *testing.T) {
	for _, tc := range []struct {
		name string
		to   []int
	}{
		{"two swap", []int{2, 1}},
		{"cycle of three", []int{2, 3, 1}},
		{"cycle the other way", []int{3, 1, 2}},
		{"chain up to a free name", []int{2, 3, 4}},
		{"two swaps and a chain", []int{2, 1, 4, 3, 6, 7}},
	} {
		fx := newFixture(t)
		set := renumbered(tc.to...)
		jobID, objects := fx.planRenames(t, set)
		if err := fx.run(t, fx.job(oneRoot), jobID); err != nil {
			t.Fatalf("%s: Run: %v", tc.name, err)
		}
		fx.renamed(t, tc.name, set, jobID, objects)
	}
}

// cuttingFS ends the run's context before or after its nth rename, so everything behind that rename is lost.
type cuttingFS struct {
	fsx.FS
	stop      context.CancelFunc
	remaining *int
	after     bool
}

func (c cuttingFS) Rename(from, to string) error {
	*c.remaining--
	if *c.remaining != 0 {
		return c.FS.Rename(from, to)
	}
	c.stop()
	if !c.after {
		return context.Canceled
	}
	return c.FS.Rename(from, to)
}

func TestJob_ARenameCycleStoppedAtAnyRenameIsFinishedByTheNextRun(t *testing.T) {
	for _, to := range [][]int{{2, 1}, {2, 3, 1}, {3, 1, 2}} {
		for _, after := range []bool{false, true} {
			for cut := 1; ; cut++ {
				fx := newFixture(t)
				set := renumbered(to...)
				jobID, objects := fx.planRenames(t, set)
				whole := fx.fsys
				ctx, stop := context.WithCancel(t.Context())
				remaining := cut
				fx.fsys = cuttingFS{FS: whole, stop: stop, remaining: &remaining, after: after}
				data, err := json.Marshal(moverjob.Payload{MoveJobID: jobID})
				if err != nil {
					t.Fatal(err)
				}
				_ = fx.job(oneRoot).Run(ctx, jobs.Job{Type: moverjob.JobType, Payload: data})
				stop()
				fx.fsys = whole
				if remaining > 0 {
					break
				}
				label := fmt.Sprintf("%v cut at rename %d (after=%v)", to, cut, after)
				if err := fx.run(t, fx.job(oneRoot), jobID); err != nil {
					t.Fatalf("%s: Run: %v", label, err)
				}
				fx.renamed(t, label, set, jobID, objects)
			}
		}
	}
}

// A run stopped between recording a new path and marking the item done must not take the file now at the old name.
func TestJob_ARerunOfSwappedFilesRemovesNothing(t *testing.T) {
	fx := newFixture(t)
	set := renumbered(2, 1)
	set.content = []string{"identical", "identical"}
	jobID, objects := fx.planRenames(t, set)
	if err := fx.run(t, fx.job(oneRoot), jobID); err != nil {
		t.Fatal(err)
	}
	for _, object := range objects {
		if err := library.NewMoveJobs(fx.store).SetItemState(t.Context(), jobID, object, library.MoveItemVerified, ""); err != nil {
			t.Fatal(err)
		}
	}
	if err := fx.run(t, fx.job(oneRoot), jobID); err != nil {
		t.Fatal(err)
	}
	fx.renamed(t, "rerun", set, jobID, objects)
}

// refusingFS will not rename one file.
type refusingFS struct {
	fsx.FS
	refused string
}

func (r refusingFS) Rename(from, to string) error {
	if from == r.refused {
		return errors.New("refused")
	}
	return r.FS.Rename(from, to)
}

func TestJob_AFailedSwapGivesTheSetAsideFileItsNameBack(t *testing.T) {
	fx := newFixture(t)
	set := renumbered(2, 1)
	jobID, objects := fx.planRenames(t, set)
	whole := fx.fsys
	fx.fsys = refusingFS{FS: whole, refused: "/root1/" + set.from[1] + ".mkv"}
	if err := fx.run(t, fx.job(oneRoot), jobID); err != nil {
		t.Fatal(err)
	}
	fx.fsys = whole
	for index, object := range objects {
		paths, err := library.NewPhysical(fx.store).PathsForObject(t.Context(), object)
		if err != nil || len(paths) != 1 || paths[0].RelPath != set.from[index]+".mkv" {
			t.Errorf("paths of file %d = %+v, %v", index+1, paths, err)
		}
		for extension, want := range map[string]string{".mkv": set.content[index], ".srt": "subtitle " + set.content[index]} {
			if got := fx.readFile(t, "/root1/"+set.from[index]+extension); got != want {
				t.Errorf("%s%s holds %q, want %q", set.from[index], extension, got, want)
			}
		}
	}
}

// A file shared with another library is renamed at its further path there, the waiting name included.
func TestJob_SwapsFurtherPathsAndLeavesThePrimaryOnes(t *testing.T) {
	fx := newFixture(t)
	set := renumbered(2, 1)
	var moves []mover.PlannedMove
	var objects []int64
	for index := range set.from {
		home := fmt.Sprintf("Home/%d.mkv", index)
		fx.writeFile(t, "/root2/"+home, set.content[index])
		fx.writeFile(t, "/root1/"+set.from[index]+".mkv", set.content[index])
		object := fx.registerObject(t, 2, home, set.content[index])
		if err := library.NewObjectLinks(fx.store).AddLinkedPath(t.Context(), object, 1, set.from[index]+".mkv", library.LinkHardlink, 0); err != nil {
			t.Fatal(err)
		}
		objects = append(objects, object)
		moves = append(moves, mover.PlannedMove{
			MediaObjectID: object, SourceRootFolderID: 1, SourceRelPath: set.from[index] + ".mkv", DestRootFolderID: 1,
			DestRelPath: set.to[index] + ".mkv", SizeBytes: int64(len(set.content[index])),
		})
	}
	jobID, err := moverjob.Record(t.Context(), library.NewMoveJobs(fx.store),
		library.NewMoveJob{Reason: string(mover.ReasonRename), CreatedAt: fx.clock.Now().Unix()}, mover.MovePlan{Moves: moves}, false)
	if err != nil {
		t.Fatal(err)
	}
	roots := fakeRoots{1: {Path: "/root1", FSID: "fs-a"}, 2: {Path: "/root2", FSID: "fs-b"}}
	if err := fx.run(t, fx.job(roots), jobID); err != nil {
		t.Fatal(err)
	}
	for index, object := range objects {
		paths, err := library.NewPhysical(fx.store).PathsForObject(t.Context(), object)
		if err != nil {
			t.Fatal(err)
		}
		got := map[int64]string{}
		for _, path := range paths {
			got[path.RootFolderID] = path.RelPath
		}
		want := map[int64]string{1: set.to[index] + ".mkv", 2: fmt.Sprintf("Home/%d.mkv", index)}
		if !reflect.DeepEqual(got, want) || fx.readFile(t, "/root1/"+set.to[index]+".mkv") != set.content[index] {
			t.Errorf("file %d: paths = %v, want %v", index+1, got, want)
		}
	}
}
