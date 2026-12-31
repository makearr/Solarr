package app

import (
	"log/slog"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/storetest"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/migrations"
)

// The held tasks are released only when no scan is waiting or running, whatever else the queue holds (TRACK-18).
func TestScansIdle(t *testing.T) {
	for name, test := range map[string]struct {
		counts map[jobs.State]map[jobs.Pool]int64
		want   bool
	}{
		"nothing queued":            {map[jobs.State]map[jobs.Pool]int64{}, true},
		"only an import is running": {map[jobs.State]map[jobs.Pool]int64{jobs.StateRunning: {jobs.PoolImport: 2}}, true},
		"a finished scan":           {map[jobs.State]map[jobs.Pool]int64{jobs.StateSucceeded: {jobs.PoolScan: 4}}, true},
		"a scan waiting":            {map[jobs.State]map[jobs.Pool]int64{jobs.StatePending: {jobs.PoolScan: 1}}, false},
		"a scan running":            {map[jobs.State]map[jobs.Pool]int64{jobs.StateRunning: {jobs.PoolScan: 1}}, false},
		"a rescan leased":           {map[jobs.State]map[jobs.Pool]int64{jobs.StateLeased: {jobs.PoolRescan: 1}}, false},
	} {
		if got := scansIdle(test.counts); got != test.want {
			t.Errorf("%s: idle = %v, want %v", name, got, test.want)
		}
	}
}

// An unreachable download client is asked again with only the clients still unreachable, until the bound (TRACK-18).
func TestNextRestoreRetry(t *testing.T) {
	next, again := nextRestoreRetry(restoreRetryPayload{ClientIDs: []int64{1, 2}, Attempt: 1}, []int64{2})
	if want := (restoreRetryPayload{ClientIDs: []int64{2}, Attempt: 2}); !again || !reflect.DeepEqual(next, want) {
		t.Errorf("next = %+v, %v; want %+v", next, again, want)
	}
	if _, again := nextRestoreRetry(restoreRetryPayload{ClientIDs: []int64{1}, Attempt: 1}, nil); again {
		t.Error("retried with every client reached")
	}
	if _, again := nextRestoreRetry(restoreRetryPayload{ClientIDs: []int64{1}, Attempt: restoreRetryAttempts}, []int64{1}); again {
		t.Error("retried past the bound")
	}
}

// A task a person had paused stays paused after the gate, also when Solarr restarts while the gate holds the others.
func TestRestoreHeldTasks_LeavesOutWhatAPersonPaused(t *testing.T) {
	directory := t.TempDir()
	opened, err := storetest.Open(t, clock.NewSystem(), store.Config{Name: "jobs", Path: filepath.Join(directory, "jobs.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = opened.Close() })
	owner, err := migrations.Jobs()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(t.Context(), opened, directory, owner); err != nil {
		t.Fatal(err)
	}
	running := &process{fsys: fsx.NewOS(), logger: slog.New(slog.DiscardHandler), pauses: jobs.NewPauses(opened, clock.NewSystem())}
	running.config.Paths.ConfigDir = directory
	if err := running.pauses.Pause(t.Context(), "rss"); err != nil {
		t.Fatal(err)
	}
	running.writeRestoreGate("")

	want := []string{"plan", huntTaskKey, "cutoff"}
	if got := running.restoreHeldTasks(); !reflect.DeepEqual(got, want) {
		t.Errorf("held = %v, want %v", got, want)
	}
	for _, task := range want {
		if err := running.pauses.Pause(t.Context(), task); err != nil {
			t.Fatal(err)
		}
	}
	if got := running.restoreHeldTasks(); !reflect.DeepEqual(got, want) {
		t.Errorf("held after a restart = %v, want %v", got, want)
	}
}
