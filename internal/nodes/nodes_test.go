package nodes_test

import (
	"context"
	"errors"
	"path"
	"reflect"
	"regexp"
	"sync"
	"testing"

	"github.com/makearr/Solarr/internal/nodes"
)

func TestNewID_IsAFreshVersion4UUID(t *testing.T) {
	first, err := nodes.NewID()
	if err != nil {
		t.Fatal(err)
	}
	second, _ := nodes.NewID()
	if !regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`).MatchString(first) || first == second {
		t.Errorf("ids %q %q", first, second)
	}
}

func TestMapping_APathStaysInsideItsRoot(t *testing.T) {
	mapping := nodes.Mapping{Roots: map[int64]string{1: "/media/films/", 2: "/media/films/kids", 3: "relative"}}
	if got, err := mapping.Path(nodes.Ref{Root: 1, Rel: "a/b.mkv"}); err != nil || got != "/media/films/a/b.mkv" {
		t.Errorf("Path = %q %v", got, err)
	}
	for _, ref := range []nodes.Ref{{Root: 1, Rel: "../x"}, {Root: 1, Rel: "a/../../x"}, {Root: 1, Rel: "/etc/passwd"}, {Root: 1, Rel: ""}, {Root: 1, Rel: "a/.."}, {Root: 1, Rel: "../films-other/x"}} {
		if got, err := mapping.Path(ref); !errors.Is(err, nodes.ErrOutsideRoot) {
			t.Errorf("Path(%+v) = %q %v, want refused", ref, got, err)
		}
	}
	for _, ref := range []nodes.Ref{{Root: 3, Rel: "a"}, {Root: 9, Rel: "a"}} {
		if _, err := mapping.Path(ref); !errors.Is(err, nodes.ErrUnmapped) {
			t.Errorf("Path(%+v) = %v, want unmapped", ref, err)
		}
	}
	for name, want := range map[string]nodes.Ref{
		"/media/films/a.mkv":      {Root: 1, Rel: "a.mkv"},
		"/media/films/kids/a.mkv": {Root: 2, Rel: "a.mkv"},
	} {
		if got, found := mapping.Ref(name); !found || got != want {
			t.Errorf("Ref(%q) = %+v %t, want %+v", name, got, found, want)
		}
	}
	for _, name := range []string{"/media/films", "/media/filmsx/a.mkv", "/downloads/a.mkv"} {
		if got, found := mapping.Ref(name); found {
			t.Errorf("Ref(%q) = %+v, want none", name, got)
		}
	}
}

// A symlink that leaves the root is refused where refs arrive from another machine.
func TestMapping_ResolvesLinks(t *testing.T) {
	links := map[string]string{"/r": "/r", "/r/in.mkv": "/r/sub/in.mkv", "/r/out": "/elsewhere", "/r/out/x": "/elsewhere/x", "/r/dir": "/r/dir"}
	mapping := nodes.Mapping{Roots: map[int64]string{1: "/r"}, Resolve: func(name string) (string, error) {
		if target, found := links[name]; found {
			return target, nil
		}
		return "", errors.New("no such file")
	}}
	if _, err := mapping.Path(nodes.Ref{Root: 1, Rel: "in.mkv"}); err != nil {
		t.Errorf("a link inside = %v", err)
	}
	if _, err := mapping.Path(nodes.Ref{Root: 1, Rel: "out/x"}); !errors.Is(err, nodes.ErrOutsideRoot) {
		t.Errorf("a link out = %v, want refused", err)
	}
	if _, err := mapping.Path(nodes.Ref{Root: 1, Rel: "out/new"}); !errors.Is(err, nodes.ErrOutsideRoot) {
		t.Errorf("a new file below a link out = %v, want refused", err)
	}
	if got, err := mapping.Path(nodes.Ref{Root: 1, Rel: "dir/new"}); err != nil || got != path.Join("/r", "dir/new") {
		t.Errorf("a new file = %q %v", got, err)
	}
}

func node(id int64, priority int, change ...func(*nodes.NodeState)) nodes.NodeState {
	state := nodes.NodeState{ID: id, Priority: priority, Enabled: true, Online: true,
		Groups: map[nodes.Group]bool{nodes.GroupProbe: true, nodes.GroupTranscode: true, nodes.GroupFiles: true},
		Roots:  map[int64]nodes.RootAccess{1: {Mapped: true, Writable: true}}}
	for _, one := range change {
		one(&state)
	}
	return state
}

func TestAssign(t *testing.T) {
	probe := nodes.Errand{ID: "a", Group: nodes.GroupProbe, Root: 1}
	full := func(n *nodes.NodeState) { n.MaxParallel, n.Running = 1, []nodes.Running{{Group: nodes.GroupProbe}} }
	unmapped := func(n *nodes.NodeState) { n.Roots = nil }
	transfer := func(n *nodes.NodeState) { n.Roots, n.AllowTransfer, n.TempFreeBytes = nil, true, 100 }
	for name, check := range map[string]struct {
		errand nodes.Errand
		nodes  []nodes.NodeState
		want   int64
	}{
		"the higher priority":           {probe, []nodes.NodeState{node(1, 0), node(2, 5)}, 2},
		"the group's own priority":      {probe, []nodes.NodeState{node(1, 0, func(n *nodes.NodeState) { n.Priorities = map[nodes.Group]int{nodes.GroupProbe: 9} }), node(2, 5)}, 1},
		"a full higher one passes":      {probe, []nodes.NodeState{node(1, 9, full), node(2, 0)}, 2},
		"disabled":                      {probe, []nodes.NodeState{node(1, 9, func(n *nodes.NodeState) { n.Enabled = false }), node(2, 0)}, 2},
		"paused":                        {probe, []nodes.NodeState{node(1, 9, func(n *nodes.NodeState) { n.Paused = true }), node(2, 0)}, 2},
		"offline":                       {probe, []nodes.NodeState{node(1, 9, func(n *nodes.NodeState) { n.Online = false }), node(2, 0)}, 2},
		"the group off":                 {probe, []nodes.NodeState{node(1, 9, func(n *nodes.NodeState) { n.Groups = nil }), node(2, 0)}, 2},
		"without the folder":            {probe, []nodes.NodeState{node(1, 9, unmapped), node(2, 0)}, 2},
		"a write on a read folder":      {nodes.Errand{ID: "w", Group: nodes.GroupFiles, Root: 1, NeedsWrite: true}, []nodes.NodeState{node(1, 9, func(n *nodes.NodeState) { n.Roots = map[int64]nodes.RootAccess{1: {Mapped: true}} }), node(2, 0)}, 2},
		"mapped before transfer":        {nodes.Errand{Group: nodes.GroupProbe, Root: 1, Transferable: true}, []nodes.NodeState{node(1, 0, transfer), node(2, 0)}, 2},
		"transfer by priority":          {nodes.Errand{Group: nodes.GroupProbe, Root: 1, Transferable: true, SizeBytes: 50}, []nodes.NodeState{node(1, 9, transfer), node(2, 0)}, 1},
		"no room to transfer":           {nodes.Errand{Group: nodes.GroupProbe, Root: 1, Transferable: true, SizeBytes: 51}, []nodes.NodeState{node(1, 9, transfer), node(2, 0)}, 2},
		"a local disk first":            {probe, []nodes.NodeState{node(1, 0), node(2, 0, func(n *nodes.NodeState) { n.Roots = map[int64]nodes.RootAccess{1: {Mapped: true, Local: true}} })}, 2},
		"the least busy":                {probe, []nodes.NodeState{node(1, 0, func(n *nodes.NodeState) { n.Running = []nodes.Running{{Group: nodes.GroupProbe}} }), node(2, 0)}, 2},
		"the preferred among equals":    {nodes.Errand{Group: nodes.GroupProbe, Root: 1, PreferNode: 2}, []nodes.NodeState{node(1, 0), node(2, 0)}, 2},
		"not the preferred below":       {nodes.Errand{Group: nodes.GroupProbe, Root: 1, PreferNode: 2}, []nodes.NodeState{node(1, 1), node(2, 0)}, 1},
		"the lowest id last":            {probe, []nodes.NodeState{node(2, 0), node(1, 0)}, 1},
		"the built-in has every folder": {probe, []nodes.NodeState{node(1, 0, unmapped, func(n *nodes.NodeState) { n.Builtin = true })}, 1},
		"a full lane": {nodes.Errand{Group: nodes.GroupTranscode, Lane: "gpu", Root: 1}, []nodes.NodeState{node(1, 9, func(n *nodes.NodeState) {
			n.Lanes = map[string]int{"gpu": 1}
			n.Running = []nodes.Running{{Group: nodes.GroupTranscode, Lane: "gpu"}}
		}), node(2, 0, func(n *nodes.NodeState) { n.Lanes = map[string]int{"gpu": 1} })}, 2},
		"a lane it lacks": {nodes.Errand{Group: nodes.GroupTranscode, Lane: "gpu", Root: 1}, []nodes.NodeState{node(1, 9)}, 0},
		"nobody":          {probe, []nodes.NodeState{node(1, 0, unmapped)}, 0},
	} {
		got := nodes.Assign([]nodes.Errand{check.errand}, check.nodes)
		var to int64
		if len(got) == 1 {
			to = got[0].Node
		}
		if to != check.want {
			t.Errorf("%s: assigned to %d, want %d", name, to, check.want)
		}
	}
}

// The more urgent errand takes the one free slot, and a second errand counts the first.
func TestAssign_Order(t *testing.T) {
	one := node(1, 0, func(n *nodes.NodeState) { n.MaxParallel = 1 })
	waiting := []nodes.Errand{{ID: "a", Group: nodes.GroupProbe, Root: 1}, {ID: "b", Group: nodes.GroupProbe, Root: 1, Priority: 1}}
	want := []nodes.Assignment{{Errand: 1, Node: 1}}
	if got := nodes.Assign(waiting, []nodes.NodeState{one}); !reflect.DeepEqual(got, want) {
		t.Errorf("Assign = %+v, want %+v", got, want)
	}
}

type switchable struct {
	mu     sync.Mutex
	states []nodes.NodeState
}

func (s *switchable) list() []nodes.NodeState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]nodes.NodeState(nil), s.states...)
}

func (s *switchable) set(states ...nodes.NodeState) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.states = states
}

type lossy struct{ lost *int }

func (l lossy) Run(ctx context.Context, errand nodes.Errand) error {
	if *l.lost > 0 {
		*l.lost--
		return nodes.ErrLost
	}
	return errand.Run(ctx)
}

func TestBroker(t *testing.T) {
	configured := &switchable{}
	lost := 0
	broker := nodes.NewBroker(configured.list, func(int64) nodes.Runner { return lossy{lost: &lost} })
	ran := 0
	errand := nodes.Errand{ID: "a", Group: nodes.GroupProbe, Root: 1, Run: func(context.Context) error { ran++; return nil }}

	if err := broker.Do(t.Context(), errand); !errors.Is(err, nodes.ErrNoRunner) {
		t.Fatalf("no node = %v", err)
	}
	configured.set(node(1, 0))
	lost = 2
	if err := broker.Do(t.Context(), errand); err != nil || ran != 1 {
		t.Fatalf("a lost runner = %v after %d runs", err, ran)
	}

	// A paused node is waited for, and takes the errand when it is resumed.
	configured.set(node(1, 0, func(n *nodes.NodeState) { n.Paused = true }))
	finished := make(chan error)
	go func() { finished <- broker.Do(t.Context(), errand) }()
	ctx, cancel := context.WithCancel(t.Context())
	cancelled := make(chan error)
	go func() { cancelled <- broker.Do(ctx, errand) }()
	cancel()
	if err := <-cancelled; !errors.Is(err, context.Canceled) {
		t.Fatalf("a withdrawn errand = %v", err)
	}
	configured.set(node(1, 0))
	for done := false; !done; {
		broker.Changed()
		select {
		case err := <-finished:
			if err != nil || ran != 2 {
				t.Fatalf("after the resume = %v, %d runs", err, ran)
			}
			done = true
		default:
		}
	}
	if held := broker.Running(); len(held[1]) != 0 {
		t.Errorf("slots left taken: %+v", held)
	}
}
