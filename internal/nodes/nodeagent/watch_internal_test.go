package nodeagent

import (
	"context"
	"log/slog"
	"reflect"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/api/apiclient/gen"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fswatch"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/scanning/watch"
)

type changesOnly struct {
	Calls
	reported chan gen.NodeChanges
}

func (c changesOnly) Changes(_ context.Context, body gen.NodeChanges) error {
	c.reported <- body
	return nil
}

type stillNotifier struct{}

func (stillNotifier) Add(string) error             { return nil }
func (stillNotifier) Remove(string)                {}
func (stillNotifier) RemoveTree(string)            {}
func (stillNotifier) Watching(string) bool         { return true }
func (stillNotifier) Count() int                   { return 0 }
func (stillNotifier) Events() <-chan fswatch.Event { return nil }
func (stillNotifier) Close() error                 { return nil }

// A node that starts watching asks for one scan of each root, for what changed before; the same roots ask for no other.
func TestWatch_AsksForWhatChangedBefore(t *testing.T) {
	disk := fsx.NewMem(clock.NewFakeAtEpoch())
	if err := disk.MkdirAll("/nas/music/band", 0o755); err != nil {
		t.Fatal(err)
	}
	calls := changesOnly{reported: make(chan gen.NodeChanges, 8)}
	agent := &Agent{logger: slog.New(slog.DiscardHandler), config: Config{
		ID: "node", FS: disk, Clock: clock.NewFakeAtEpoch(), Watcher: func() (watch.Notifier, error) { return stillNotifier{}, nil },
	}}
	one := &master{agent: agent, name: "main", calls: calls, mapping: map[int64]string{3: "/nas/music"}}
	one.watch(t.Context(), []int64{3, 9})
	select {
	case got := <-calls.reported:
		if want := (gen.NodeChanges{InstanceId: "node", RootFolderId: 3, Directories: []string{}, Full: true}); !reflect.DeepEqual(got, want) {
			t.Errorf("reported %+v, want %+v", got, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("nothing was reported")
	}
	one.watch(t.Context(), []int64{3, 9})
	one.stopWatching()
	if len(calls.reported) > 0 {
		t.Errorf("reported again: %+v", <-calls.reported)
	}
}
