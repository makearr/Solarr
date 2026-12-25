package nodes_test

import (
	"context"
	"errors"
	"testing"

	"github.com/makearr/Solarr/internal/nodes"
)

// A sweep holds no slot, so the reads it waits for can run on a node with one.
func TestAssign_ASweepTakesNoSlot(t *testing.T) {
	groups := map[nodes.Group]bool{nodes.GroupScan: true}
	node := nodes.NodeState{ID: 1, Builtin: true, Online: true, Enabled: true, Groups: groups, MaxParallel: 1}
	read := nodes.Errand{ID: "read", Kind: nodes.KindTagsRead, Group: nodes.GroupScan, Root: 1}
	node.Running = []nodes.Running{{ID: "sweep", Kind: nodes.KindScanSweep, Group: nodes.GroupScan}}
	if got := nodes.Assign([]nodes.Errand{read}, []nodes.NodeState{node}); len(got) != 1 {
		t.Errorf("a read beside a running sweep: %+v", got)
	}
	node.Running = []nodes.Running{{ID: "other", Kind: nodes.KindTagsRead, Group: nodes.GroupScan}}
	sweep := nodes.Errand{ID: "sweep", Kind: nodes.KindScanSweep, Group: nodes.GroupScan, Root: 1}
	if got := nodes.Assign([]nodes.Errand{read, sweep}, []nodes.NodeState{node}); len(got) != 1 || got[0].Errand != 1 {
		t.Errorf("on a full node only the sweep runs: %+v", got)
	}
}

type lost struct{ runs int }

func (l *lost) Run(context.Context, nodes.Errand) error {
	l.runs++
	if l.runs > 1 {
		return nil
	}
	return nodes.ErrLost
}

func TestBroker_AnErrandOnceIsNotRunAgain(t *testing.T) {
	for _, once := range []bool{true, false} {
		node := &lost{}
		broker := nodes.NewBroker(func() []nodes.NodeState {
			return []nodes.NodeState{{ID: 1, Builtin: true, Online: true, Enabled: true, Groups: map[nodes.Group]bool{nodes.GroupScan: true}}}
		}, func(int64) nodes.Runner { return node })
		err := broker.Do(t.Context(), nodes.Errand{ID: "one", Group: nodes.GroupScan, Root: 1, Once: once})
		if once != errors.Is(err, nodes.ErrLost) || (once && node.runs != 1) || (!once && node.runs != 2) {
			t.Errorf("once %t: %v after %d runs", once, err, node.runs)
		}
	}
}
