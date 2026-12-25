package nodes_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/nodes"
)

func TestAssign_OwnCapAndCeilings(t *testing.T) {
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
		"ceiling counts the earlier lane": {node: nodes.NodeState{Ceilings: []string{"cpu", "gpu"}, Lanes: map[string]int{"cpu": 2, "gpu": 1},
			Running: []nodes.Running{{Group: nodes.GroupTranscode, Lane: "cpu"}}}, errand: encode},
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
	err := broker.Do(t.Context(), nodes.Errand{ID: "a", Group: nodes.GroupProbe, Assigned: func(int64) { assigned++ }})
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
