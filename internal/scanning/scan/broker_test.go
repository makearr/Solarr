package scan_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/nodes"
	"github.com/makearr/Solarr/internal/nodes/delegate"
	"github.com/makearr/Solarr/internal/scanning/scan"
)

// losing runs errands here, and loses the node after a number of batches of the first sweep.
type losing struct {
	kinds []nodes.Kind
}

func (l *losing) Run(ctx context.Context, errand nodes.Errand) error {
	l.kinds = append(l.kinds, errand.Kind)
	return errand.Run(ctx)
}

// lossy is a walker whose first sweep ends as a lost node's does, after some batches.
type lossy struct {
	scan.Walker
	left *int
}

func (l lossy) Sweep(ctx context.Context, root string, state scan.State, options scan.Options, emit func(context.Context, scan.Batch) error) (scan.Result, error) {
	options.GatherFiles = 0
	return l.Walker.Sweep(ctx, root, state, options, func(ctx context.Context, batch scan.Batch) error {
		if *l.left == 0 {
			return nodes.ErrLost
		}
		*l.left--
		return emit(ctx, batch)
	})
}

var scannedTree = []string{"a/1.flac", "a/2.flac", "b/c/3.flac", "b/4.flac", "d/5.flac", "d/notes.txt"}

// swept is what a full scan of the tree handed on and persisted.
func swept(t *testing.T, through bool, lostAfter int) (string, int64) {
	t.Helper()
	fixture := newJobFixture(t, scannedTree...)
	node := &losing{}
	left := lostAfter
	config := scan.Config{
		FS: fixture.fsys, Scans: library.NewScans(fixture.store), Roots: fixture.roots,
		Tool: fixture.tool, Sweeps: scan.Always{Consumer: fixture.recorder, Include: scan.IsAudio}, Physical: library.NewPhysical(fixture.store),
		Clock: fixture.clock, Logger: slog.New(slog.DiscardHandler),
	}
	if through {
		broker := nodes.NewBroker(func() []nodes.NodeState {
			return []nodes.NodeState{{ID: 1, Builtin: true, Online: true, Enabled: true, MaxParallel: 1, Groups: map[nodes.Group]bool{nodes.GroupScan: true}}}
		}, func(int64) nodes.Runner { return node })
		seam := delegate.Seam{Broker: func() *nodes.Broker { return broker }, Roots: func() map[int64]string { return map[int64]string{1: fixture.root} }}
		config.Walker = func(local scan.Sweeper) scan.Walker {
			if lostAfter < 0 {
				return seam.Walker(local)
			}
			return seam.Walker(lossy{Walker: local, left: &left})
		}
	}
	handler := scan.NewJob(config)
	err := fixture.run(t, handler, scan.Payload{RootFolderID: 1, Full: true})
	if lostAfter >= 0 {
		if !errors.Is(err, nodes.ErrLost) {
			t.Fatalf("Run = %v, want the lost node", err)
		}
		left = len(scannedTree)
		err = fixture.run(t, handler, scan.Payload{RootFolderID: 1, Full: true})
	}
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if through && !slices.Contains(node.kinds, nodes.KindScanSweep) {
		t.Errorf("no sweep errand: %v", node.kinds)
	}
	observed := fixture.recorder.paths()
	progress := fixture.progress(t)
	return fmt.Sprintf("%v through %q cursor %q files %d", slices.Compact(observed),
		progress.SweptThrough, progress.Cursor, progress.FilesFound), progress.DirectoriesRead
}

// G5: the same tree scanned through the broker ends the same, also when the node is lost part-way.
func TestJob_ThroughTheBrokerEndsAsTheDirectScan(t *testing.T) {
	want, directories := swept(t, false, -1)
	if got, read := swept(t, true, -1); got != want || read != directories {
		t.Errorf("through the broker: %s, %d directories\ndirect: %s, %d", got, read, want, directories)
	}
	got, read := swept(t, true, 2)
	if got != want {
		t.Errorf("resumed after a lost node: %s\ndirect: %s", got, want)
	}
	// The second run resumes at what the first committed instead of starting over.
	if read >= directories {
		t.Errorf("the resumed run read %d directories of %d", read, directories)
	}
}
