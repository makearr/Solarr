package renamejob_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/moving/mover"
	"github.com/makearr/Solarr/internal/moving/placement"
	"github.com/makearr/Solarr/internal/moving/renamejob"
)

type roots map[int64]settings.RootFolder

func (r roots) RootFolder(id int64) (settings.RootFolder, bool) {
	root, ok := r[id]
	return root, ok
}

// noJobs fails the test if anything is persisted.
type noJobs struct{ t *testing.T }

func (n noJobs) Create(context.Context, library.NewMoveJob) (int64, error) {
	n.t.Fatal("a preview created a move job")
	return 0, nil
}

func (n noJobs) AddItems(context.Context, int64, []library.NewMoveItem) error {
	n.t.Fatal("a preview added move items")
	return nil
}

// A preview on a root mounted read only still names every file, with the refusal beside it (user, 2026-10-23).
func TestStart_PreviewNamesFilesOnARootItMayNotChange(t *testing.T) {
	cfg := renamejob.Config{
		Roots:    roots{1: {ID: 1, Online: true, Writable: false}},
		MoveJobs: noJobs{t},
	}
	targets := []renamejob.Target{{MediaObjectID: 7, WorkID: 3, SizeBytes: 10, CurrentRelPath: "a/old.flac", ProposedRelPath: "a/new.flac"}}

	plan, jobID, _, err := renamejob.Start(t.Context(), cfg, 1, 0, targets, true)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	wantMoves := []mover.PlannedMove{{
		MediaObjectID: 7, SourceRootFolderID: 1, SourceRelPath: "a/old.flac", DestRootFolderID: 1,
		DestRelPath: "a/new.flac", SizeBytes: 10, AffinityKey: "work:3",
	}}
	wantRefused := []mover.RefusedFile{{MediaObjectID: 7, SourceRelPath: "a/old.flac", AffinityKey: "work:3", Reason: "destination root 1 is not writable"}}
	if jobID != 0 || !reflect.DeepEqual(plan.Moves, wantMoves) || !reflect.DeepEqual(plan.Refused, wantRefused) {
		t.Errorf("preview = job %d, moves %+v, refused %+v; want no job, the rename named and refused", jobID, plan.Moves, plan.Refused)
	}
}

// A rename started by hand on a read-only root copies the file to the library's writable root under its new name and leaves the original.
func TestStart_ARenameOnAReadOnlyRootCopiesToTheWritableOne(t *testing.T) {
	jobs := &recordedJobs{}
	cfg := renamejob.Config{
		Roots: roots{
			1: {ID: 1, Online: true, Writable: true, ReadOnly: true},
			2: {ID: 2, Online: true, Writable: true},
		},
		MoveJobs: jobs, Queue: newQueue(t),
		LibraryRoots: func(int64) []placement.RootCandidate {
			return []placement.RootCandidate{
				{RootFolderID: 1, Online: true, Writable: true, ReadOnly: true, AcceptsNew: true, FreeBytes: 1000, TotalBytes: 2000},
				{RootFolderID: 2, Online: true, Writable: true, AcceptsNew: true, FreeBytes: 1000, TotalBytes: 2000},
			}
		},
	}
	targets := []renamejob.Target{{MediaObjectID: 7, WorkID: 3, SizeBytes: 10, CurrentRelPath: "a/old.flac", ProposedRelPath: "a/new.flac"}}

	preview, previewJob, _, err := renamejob.Start(t.Context(), cfg, 1, 9, targets, true)
	if err != nil {
		t.Fatal(err)
	}
	if previewJob != 0 || len(preview.Moves) != 1 || preview.Moves[0].DestRootFolderID != 2 || preview.Moves[0].SizeBytes != 10 || len(preview.Refused) != 0 {
		t.Fatalf("preview = job %d %+v, want a 10-byte copy to root 2 and no refusal", previewJob, preview)
	}
	_, jobID, _, err := renamejob.Start(t.Context(), cfg, 1, 9, targets, false)
	if err != nil {
		t.Fatal(err)
	}
	if jobID != 7 || len(jobs.items) != 1 || !jobs.items[0].KeepSource || jobs.items[0].DestRootID != 2 || jobs.items[0].DestRelPath != "a/new.flac" {
		t.Errorf("job %d items %+v, want a copy (source kept) to root 2 as a/new.flac", jobID, jobs.items)
	}
}
