package probe_test

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/nodes"
	"github.com/makearr/Solarr/internal/nodes/delegate"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/mediatool"
	"github.com/makearr/Solarr/internal/scanning/probe"
)

// cluster is the built-in node and two others with 2 and 3 slots; it holds the first tag reads until all six are busy.
type cluster struct {
	mu          sync.Mutex
	paused      bool
	held        map[int64]int
	together    map[int64]int
	all         chan struct{}
	afterPause  map[int64]int
	broker      *nodes.Broker
	pauseSecond bool
	t           *testing.T
}

func (c *cluster) states() []nodes.NodeState {
	c.mu.Lock()
	defer c.mu.Unlock()
	on := map[nodes.Group]bool{}
	for _, group := range nodes.Groups {
		on[group] = true
	}
	other := func(id int64, slots int) nodes.NodeState {
		return nodes.NodeState{ID: id, Online: true, Enabled: true, Groups: on, MaxParallel: slots,
			Roots: map[int64]nodes.RootAccess{1: {Mapped: true}}}
	}
	second := other(2, 2)
	second.Paused = c.paused
	return []nodes.NodeState{{ID: 1, Builtin: true, Online: true, Enabled: true, Groups: on}, second, other(3, 3)}
}

type clusterNode struct {
	cluster *cluster
	id      int64
}

func (n clusterNode) Run(ctx context.Context, errand nodes.Errand) error {
	c := n.cluster
	c.mu.Lock()
	if c.paused {
		c.afterPause[n.id]++
	}
	if errand.Kind != nodes.KindTagsRead {
		c.mu.Unlock()
		return errand.Run(ctx)
	}
	select {
	case <-c.all:
		c.mu.Unlock()
		return errand.Run(ctx)
	default:
	}
	c.held[n.id]++
	if c.held[1] == 1 && c.held[2] == 2 && c.held[3] == 3 {
		c.together = map[int64]int{1: c.held[1], 2: c.held[2], 3: c.held[3]}
		c.paused = c.pauseSecond
		close(c.all)
	}
	c.mu.Unlock()
	select {
	case <-c.all:
	case <-time.After(20 * time.Second):
		c.t.Error("the six slots were never busy at once")
		c.mu.Lock()
		select {
		case <-c.all:
		default:
			close(c.all)
		}
		c.mu.Unlock()
	}
	return errand.Run(ctx)
}

func spreadSweep(t *testing.T, root string, names []string, tool mediatool.Tool, hash func(context.Context, string) (string, error), slots nodes.Slots) map[string][]string {
	t.Helper()
	opened := newLibrary(t)
	physical := library.NewPhysical(opened)
	files := make([]library.PhysicalFile, len(names))
	for index, name := range names {
		files[index] = library.PhysicalFile{RelPath: name, SizeBytes: 200 << 10, QuickHash: name, FirstSeenAt: time.Unix(0, 0)}
	}
	if _, err := physical.RegisterBatch(t.Context(), 1, files); err != nil {
		t.Fatal(err)
	}
	job := probe.NewJob(probe.Config{
		Physical: physical, Coverage: library.NewProbeCoverage(opened, clock.NewFakeAtEpoch()),
		Roots: fakeRoots{1: settings.RootFolder{ID: 1, Path: root, Online: true}}, Tool: tool, OSHash: hash, Slots: slots,
		FS: fsx.NewOS(), Clock: clock.NewFakeAtEpoch(), Logger: slog.New(slog.DiscardHandler),
	})
	if err := job.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	return rows(t, opened)
}

func manyTracks(t *testing.T) (string, []string) {
	t.Helper()
	root := t.TempDir()
	names := make([]string, 96)
	for index := range names {
		names[index] = fmt.Sprintf("track%02d.flac", index)
		content := make([]byte, 200<<10)
		content[0] = byte(index + 1)
		if err := os.WriteFile(filepath.Join(root, names[index]), content, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root, names
}

// The other nodes add to this machine's work, a paused one hands its share on, and the rows are those of no nodes.
func TestJob_EveryNodesSlotsAreBusyAtOnce(t *testing.T) {
	root, names := manyTracks(t)
	oshash := func(_ context.Context, name string) (string, error) {
		return library.OSHash(fsx.NewOS(), name, 200<<10)
	}
	direct := spreadSweep(t, root, names, mediatool.New(binaries{}, 2), nil, nil)

	for _, pause := range []bool{false, true} {
		shared := &cluster{t: t, held: map[int64]int{}, afterPause: map[int64]int{}, all: make(chan struct{}), pauseSecond: pause}
		shared.broker = nodes.NewBroker(shared.states, func(id int64) nodes.Runner { return clusterNode{cluster: shared, id: id} })
		seam := delegate.Seam{
			Broker: func() *nodes.Broker { return shared.broker },
			Roots:  func() map[int64]string { return map[int64]string{1: root} },
		}
		got := spreadSweep(t, root, names, seam.Tool(mediatool.New(binaries{}, 2)), seam.OSHash(oshash), shared.broker.Slots)
		if want := map[int64]int{1: 1, 2: 2, 3: 3}; !reflect.DeepEqual(shared.together, want) {
			t.Errorf("paused %v: busy together %v, want %v", pause, shared.together, want)
		}
		if pause && (shared.afterPause[2] != 0 || shared.afterPause[3] == 0 || shared.afterPause[1] == 0) {
			t.Errorf("errands started after node 2 was paused: %v", shared.afterPause)
		}
		for table, want := range direct {
			if !reflect.DeepEqual(got[table], want) {
				t.Errorf("paused %v, %s:\n shared %v\n direct %v", pause, table, got[table], want)
			}
		}
	}
}

// slow counts how many tool calls run at once.
type slow struct {
	binaries
	mu            sync.Mutex
	running, peak int
}

func (s *slow) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	return s.RunInput(ctx, nil, name, args...)
}

func (s *slow) RunInput(ctx context.Context, input []byte, name string, args ...string) ([]byte, error) {
	s.mu.Lock()
	s.running++
	s.peak = max(s.peak, s.running)
	s.mu.Unlock()
	time.Sleep(10 * time.Millisecond)
	defer func() {
		s.mu.Lock()
		s.running--
		s.mu.Unlock()
	}()
	return s.binaries.RunInput(ctx, input, name, args...)
}

// G5: with only the built-in node as many files are read at once as with no broker.
func TestJob_TheBuiltinNodeAloneReadsAsManyAtOnce(t *testing.T) {
	root, names := manyTracks(t)
	on := map[nodes.Group]bool{}
	for _, group := range nodes.Groups {
		on[group] = true
	}
	broker := nodes.NewBroker(func() []nodes.NodeState {
		return []nodes.NodeState{{ID: 1, Builtin: true, Online: true, Enabled: true, Groups: on}}
	}, func(int64) nodes.Runner { return nodes.Local{} })
	seam := delegate.Seam{
		Broker: func() *nodes.Broker { return broker },
		Roots:  func() map[int64]string { return map[int64]string{1: root} },
	}
	direct, shared := &slow{}, &slow{}
	spreadSweep(t, root, names, mediatool.New(direct, 2), nil, nil)
	spreadSweep(t, root, names, seam.Tool(mediatool.New(shared, 2)), nil, broker.Slots)
	if direct.peak < 2 || direct.peak != shared.peak {
		t.Errorf("tool calls at once: %d without nodes, %d with the built-in node only", direct.peak, shared.peak)
	}
}

type kindsByNode struct {
	mu   sync.Mutex
	seen map[int64]map[nodes.Kind]int
}

type recorder struct {
	kinds *kindsByNode
	id    int64
}

func (r recorder) Run(ctx context.Context, errand nodes.Errand) error {
	r.kinds.mu.Lock()
	if r.kinds.seen[r.id] == nil {
		r.kinds.seen[r.id] = map[nodes.Kind]int{}
	}
	r.kinds.seen[r.id][errand.Kind]++
	r.kinds.mu.Unlock()
	return errand.Run(ctx)
}

// A busy disk holds back the backlog on this machine only: another node with room is given the files.
func TestJob_ABusyDiskHoldsBackOnlyTheBuiltinNode(t *testing.T) {
	root := t.TempDir()
	name := "film.mkv"
	if err := os.WriteFile(filepath.Join(root, name), make([]byte, 200<<10), 0o644); err != nil {
		t.Fatal(err)
	}
	kinds := &kindsByNode{seen: map[int64]map[nodes.Kind]int{}}
	on := map[nodes.Group]bool{}
	for _, group := range nodes.Groups {
		on[group] = true
	}
	broker := nodes.NewBroker(func() []nodes.NodeState {
		return []nodes.NodeState{
			{ID: 1, Builtin: true, Online: true, Enabled: true, Groups: on},
			{ID: 2, Online: true, Enabled: true, Groups: on, MaxParallel: 2, Roots: map[int64]nodes.RootAccess{1: {Mapped: true}}},
		}
	}, func(id int64) nodes.Runner { return recorder{kinds: kinds, id: id} })
	seam := delegate.Seam{
		Broker: func() *nodes.Broker { return broker },
		Roots:  func() map[int64]string { return map[int64]string{1: root} },
	}
	opened := newLibrary(t)
	physical := library.NewPhysical(opened)
	file := library.PhysicalFile{RelPath: name, SizeBytes: 200 << 10, QuickHash: name, FirstSeenAt: time.Unix(0, 0)}
	if _, err := physical.RegisterBatch(t.Context(), 1, []library.PhysicalFile{file}); err != nil {
		t.Fatal(err)
	}
	job := probe.NewJob(probe.Config{
		Physical: physical, Coverage: library.NewProbeCoverage(opened, clock.NewFakeAtEpoch()),
		Roots: fakeRoots{1: settings.RootFolder{ID: 1, Path: root, Online: true}}, Tool: seam.Tool(mediatool.New(binaries{}, 2)),
		Slots: broker.Slots, DiskQuiet: func(int64) bool { return false },
		FS: fsx.NewOS(), Clock: clock.NewFakeAtEpoch(), Logger: slog.New(slog.DiscardHandler),
	})
	if err := job.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if kinds.seen[2][nodes.KindStashPhash] != 1 || kinds.seen[1][nodes.KindStashPhash] != 0 {
		t.Errorf("errands by node: %v", kinds.seen)
	}
}
