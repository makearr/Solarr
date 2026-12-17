package app

import (
	"context"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/disklatency"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/iogate"
)

type fakeLayout map[string]string

func (f fakeLayout) GroupOfPath(path string) string { return f[path] }
func (f fakeLayout) GroupOfRoot(id int64) (string, string, bool) {
	return "disk:root", "/root", id == 1
}
func (f fakeLayout) PathOfGroup(string) (string, bool) { return "", false }

func newTestTurns(layout fakeLayout) *diskTurns {
	fake := clock.NewFakeAtEpoch()
	return newDiskTurns(layout, disklatency.New(fsx.NewMem(fake), fake, time.Second), fake)
}

func TestAcquirePaths_BatchesNeedingTheSameDisksInOppositeOrderDoNotDeadlock(t *testing.T) {
	turns := newTestTurns(fakeLayout{"/a": "disk:a", "/b": "disk:b"})
	job := jobs.Job{Type: "library.probe"}
	done := make(chan struct{}, 2)
	for _, paths := range [][]string{{"/a", "/b"}, {"/b", "/a"}} {
		go func() {
			for range 50 {
				release, err := turns.TurnsFor(job).AcquirePaths(context.Background(), "", paths)
				if err != nil {
					t.Error(err)
					return
				}
				release()
			}
			done <- struct{}{}
		}()
	}
	for range 2 {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("two batches needing the same pair of disks in opposite order deadlocked")
		}
	}
}

func TestAcquire_OnlyWholeRunJobsHoldADiskForTheirRunAndUnlistedJobsAreNeverHeld(t *testing.T) {
	turns := newTestTurns(fakeLayout{})
	ctx := context.Background()
	if turns.gate.Waiting("disk:root") != 0 {
		t.Fatal("nothing should wait yet")
	}
	statistics, err := turns.Acquire(ctx, jobs.Job{Type: "library.recycle_bin_cleanup", Payload: []byte(`{"root_folder_id":1}`)})
	if err != nil {
		t.Fatal(err)
	}
	if turns.gate.Idle("disk:root", time.Hour) {
		t.Fatal("a recycle bin run of root 1 must hold a slot on that root's disk")
	}
	statistics()
	scan, err := turns.Acquire(ctx, jobs.Job{Type: "library.scan", Payload: []byte(`{"root_folder_id":1}`)})
	if err != nil {
		t.Fatal(err)
	}
	if !turns.gate.Idle("disk:root", 0) {
		t.Fatal("a scan takes its turns per directory, not a slot for its run")
	}
	scan()
	probe, err := turns.Acquire(ctx, jobs.Job{Type: "library.probe"})
	if err != nil {
		t.Fatal(err)
	}
	probe()
	other, err := turns.Acquire(ctx, jobs.Job{Type: "acquire.hunt"})
	if err != nil {
		t.Fatal(err)
	}
	other()
	if !turns.gate.Idle(unknownDiskGroup, time.Hour) {
		t.Fatal("per-batch and unlisted jobs must not take the shared group for their run")
	}
}

var _ iogate.Turns = jobTurns{}

func TestStallPolicy_EveryDiskClassWaitsItsOwnTimeBeforeRestarting(t *testing.T) {
	turns := newTestTurns(fakeLayout{})
	want := map[jobs.Type]time.Duration{
		"import.run": 15 * time.Second, "move.apply": 60 * time.Second, "library.scan": 5 * time.Minute,
		"library.video_pictures": 15 * time.Minute,
	}
	for jobType, restart := range want {
		policy, watched := turns.StallPolicy(jobs.Job{Type: jobType})
		if !watched || policy.Restart != restart || policy.Floor <= 0 {
			t.Errorf("%s: policy %+v watched %v, want a restart after %s", jobType, policy, watched, restart)
		}
	}
	for jobType := range jobClasses {
		if _, watched := turns.StallPolicy(jobs.Job{Type: jobType}); !watched {
			t.Errorf("%s has a disk class but no stall policy", jobType)
		}
	}
	if _, watched := turns.StallPolicy(jobs.Job{Type: "acquire.hunt"}); watched {
		t.Error("a job that never touches a library disk must not be watched")
	}
}
