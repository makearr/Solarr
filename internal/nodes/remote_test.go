package nodes_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/nodes"
)

func TestAssign_OwnCapAndLanes(t *testing.T) {
	probe := nodes.Errand{Group: nodes.GroupProbe, Kind: nodes.KindTagsRead, Root: 1}
	encode := nodes.Errand{Group: nodes.GroupTranscode, Kind: nodes.KindTranscodeProduce, Root: 1, Lane: "gpu"}
	for name, c := range map[string]struct {
		node   nodes.NodeState
		errand nodes.Errand
		taken  bool
	}{
		"no cap": {node: nodes.NodeState{}, errand: probe, taken: true},
		"cap free": {node: nodes.NodeState{Capped: true, Cap: 2, Running: []nodes.Running{{Group: nodes.GroupTranscode}}},
			errand: probe, taken: true},
		"cap full counts transcodes": {node: nodes.NodeState{Capped: true, Cap: 1, Running: []nodes.Running{{Group: nodes.GroupTranscode}}},
			errand: probe},
		"cap of nothing": {node: nodes.NodeState{Capped: true}, errand: probe},
		"a full lane on this machine": {node: nodes.NodeState{Builtin: true, Lanes: map[string]int{"cpu": 2, "gpu": 1},
			Running: []nodes.Running{{Group: nodes.GroupTranscode, Lane: "gpu"}}}, errand: encode},
		"lanes of their own": {node: nodes.NodeState{Lanes: map[string]int{"cpu": 2, "gpu": 1},
			Running: []nodes.Running{{Group: nodes.GroupTranscode, Lane: "cpu"}}}, errand: encode, taken: true},
		"lane not named": {node: nodes.NodeState{}, errand: encode},
	} {
		state := c.node
		state.ID, state.Enabled, state.Online = 1, true, true
		state.Groups = map[nodes.Group]bool{nodes.GroupProbe: true, nodes.GroupTranscode: true}
		state.Roots = map[int64]nodes.RootAccess{1: {Mapped: true}}
		if got := nodes.Assign([]nodes.Errand{c.errand}, []nodes.NodeState{state}); (len(got) == 1) != c.taken {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

type losing struct{ runs int }

func (l *losing) Run(context.Context, nodes.Errand) error {
	l.runs++
	return nodes.ErrLost
}

// An errand that takes every node down is given up after three.
func TestBroker_GivesUpAfterThreeLostNodes(t *testing.T) {
	runner := &losing{}
	assigned := 0
	broker := nodes.NewBroker(func() []nodes.NodeState {
		return []nodes.NodeState{{ID: 1, Builtin: true, Online: true, Enabled: true, Groups: map[nodes.Group]bool{nodes.GroupProbe: true}}}
	}, func(int64) nodes.Runner { return runner })
	err := broker.Do(t.Context(), nodes.Errand{ID: "a", Group: nodes.GroupProbe, Assigned: func(int64, string) { assigned++ }})
	if !errors.Is(err, nodes.ErrLost) || runner.runs != 3 || assigned != 3 {
		t.Errorf("err = %v after %d runs, %d assignments", err, runner.runs, assigned)
	}
}

type watch struct{ log []bool }

func (w *watch) Waiting(on bool) { w.log = append(w.log, on) }
func (w *watch) Beat()           {}

// A job queued for a node is waiting, not hanging.
func TestBroker_AQueuedErrandMarksItsJobWaiting(t *testing.T) {
	broker := nodes.NewBroker(func() []nodes.NodeState {
		return []nodes.NodeState{{ID: 1, Builtin: true, Enabled: true, Groups: map[nodes.Group]bool{nodes.GroupProbe: true}}}
	}, func(int64) nodes.Runner { return nodes.Local{} })
	held := &watch{}
	ctx, cancel := context.WithCancel(nodes.WithWatch(t.Context(), held))
	cancel()
	_ = broker.Do(ctx, nodes.Errand{ID: "a", Group: nodes.GroupProbe})
	if len(held.log) != 2 || !held.log[0] || held.log[1] {
		t.Errorf("waiting = %v", held.log)
	}
}

func TestLiveness(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	for quiet, want := range map[time.Duration]nodes.Presence{
		0: nodes.Online, 45 * time.Second: nodes.Online, 46 * time.Second: nodes.Unreachable,
		180 * time.Second: nodes.Unreachable, 181 * time.Second: nodes.Offline,
	} {
		if got := nodes.Liveness(now, now.Add(-quiet), 45*time.Second, 180*time.Second); got != want {
			t.Errorf("quiet %s: %s, want %s", quiet, got, want)
		}
	}
	if got := nodes.Liveness(now, time.Time{}, time.Hour, time.Hour); got != nodes.Offline {
		t.Errorf("never heard from: %s", got)
	}
}

// Each machine takes a file in the lane its own hardware offers; one without a place there is no taker at all.
func TestAssign_ReadsTheLanePerNode(t *testing.T) {
	video := nodes.Errand{Group: nodes.GroupTranscode, Kind: nodes.KindTranscodeProduce, Root: 1, Transferable: true,
		LanesOn: func(node int64) []string {
			return map[int64][]string{1: {"cpu"}, 2: {"gpu", "cpu"}, 3: {"cpu"}}[node]
		}}
	on := map[nodes.Group]bool{nodes.GroupTranscode: true}
	node := func(id int64, lanes map[string]int) nodes.NodeState {
		return nodes.NodeState{ID: id, Online: true, Enabled: true, Groups: on, AllowTransfer: true, Lanes: lanes}
	}
	for name, c := range map[string]struct {
		node nodes.NodeState
		lane string
	}{
		"a GPU":                       {node(2, map[string]int{"gpu": 1}), "gpu"},
		"a GPU given no place":        {node(2, map[string]int{"gpu": 0, "cpu": 2}), "cpu"},
		"a processor":                 {node(3, map[string]int{"cpu": 2}), "cpu"},
		"places it has no engine for": {node(3, map[string]int{"gpu": 2}), ""},
		"nothing it can encode with":  {node(4, map[string]int{"cpu": 2, "gpu": 2}), ""},
		"this machine":                {nodes.NodeState{ID: 1, Builtin: true, Online: true, Enabled: true, Groups: on}, "cpu"},
	} {
		got := nodes.Assign([]nodes.Errand{video}, []nodes.NodeState{c.node})
		if c.lane == "" {
			if len(got) != 0 {
				t.Errorf("%s: assigned %+v, want nobody", name, got)
			}
			broker := nodes.NewBroker(func() []nodes.NodeState { return []nodes.NodeState{c.node} }, func(int64) nodes.Runner { return nil })
			if err := broker.Do(t.Context(), video); !errors.Is(err, nodes.ErrNoRunner) {
				t.Errorf("%s: %v, want it handed back instead of waiting for ever", name, err)
			}
			continue
		}
		if len(got) != 1 || got[0].Lane != c.lane {
			t.Errorf("%s: %+v, want lane %s", name, got, c.lane)
		}
	}
}

type laneSeen struct{ lane string }

func (l *laneSeen) Run(_ context.Context, errand nodes.Errand) error {
	l.lane = errand.Lane
	return nil
}

// A conversion learns its queue only with its node, and the node's page counts by it.
func TestBroker_TheNodeIsToldTheLaneItsErrandWasGiven(t *testing.T) {
	runner := &laneSeen{}
	broker := nodes.NewBroker(func() []nodes.NodeState {
		return []nodes.NodeState{{ID: 2, Online: true, Enabled: true, Lanes: map[string]int{"cpu": 1, "gpu": 2},
			Groups: map[nodes.Group]bool{nodes.GroupTranscode: true}, Roots: map[int64]nodes.RootAccess{1: {Mapped: true}}}}
	}, func(int64) nodes.Runner { return runner })
	err := broker.Do(t.Context(), nodes.Errand{ID: "a", Group: nodes.GroupTranscode, Root: 1, LanesOn: func(int64) []string { return []string{"gpu", "cpu"} }})
	if err != nil || runner.lane != "gpu" {
		t.Errorf("lane = %q, err %v, want the gpu queue", runner.lane, err)
	}
}
