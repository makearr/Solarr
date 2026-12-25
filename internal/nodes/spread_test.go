package nodes_test

import (
	"context"
	"testing"

	"github.com/makearr/Solarr/internal/nodes"
)

// The places other nodes offer are those of the nodes that could take the work now.
func TestBroker_Slots(t *testing.T) {
	on := map[nodes.Group]bool{nodes.GroupProbe: true}
	mapped := map[int64]nodes.RootAccess{1: {Mapped: true}}
	states := []nodes.NodeState{
		{ID: 1, Builtin: true, Online: true, Enabled: true, Groups: on},
		{ID: 2, Online: true, Enabled: true, Groups: on, Roots: mapped, MaxParallel: 4, Capped: true, Cap: 2},
		{ID: 3, Online: true, Enabled: true, Groups: on, Roots: mapped, MaxParallel: 3},
		{ID: 4, Online: true, Enabled: true, Paused: true, Groups: on, Roots: mapped, MaxParallel: 8},
		{ID: 5, Enabled: true, Groups: on, Roots: mapped, MaxParallel: 8},
		{ID: 6, Online: true, Enabled: true, Groups: on, MaxParallel: 8},
	}
	broker := nodes.NewBroker(func() []nodes.NodeState { return states }, func(int64) nodes.Runner { return nodes.Local{} })
	if builtin, remote := broker.Slots(nodes.GroupProbe, 1); !builtin || remote != 5 {
		t.Errorf("Slots = %v, %d, want true, 5", builtin, remote)
	}
	if builtin, remote := broker.Slots(nodes.GroupScan, 1); builtin || remote != 0 {
		t.Errorf("Slots of a group switched off = %v, %d, want false, 0", builtin, remote)
	}
}

// Work placed on other nodes is handed back when none is left, instead of waiting while this machine could do it.
func TestBroker_RemoteOnlyWithoutANodeFails(t *testing.T) {
	on := map[nodes.Group]bool{nodes.GroupProbe: true}
	broker := nodes.NewBroker(func() []nodes.NodeState {
		return []nodes.NodeState{{ID: 1, Builtin: true, Online: true, Enabled: true, Groups: on}}
	}, func(int64) nodes.Runner { return nodes.Local{} })
	ran := false
	errand := nodes.Errand{ID: "a", Group: nodes.GroupProbe, Root: 1, Run: func(context.Context) error { ran = true; return nil }}
	err := broker.Do(nodes.WithPlace(t.Context(), nodes.RemoteOnly), errand)
	if err == nil || ran {
		t.Fatalf("Do = %v, ran %v; want an error and no run", err, ran)
	}
	if err := broker.Do(nodes.WithPlace(t.Context(), nodes.BuiltinOnly), errand); err != nil || !ran {
		t.Fatalf("Do = %v, ran %v", err, ran)
	}
}
