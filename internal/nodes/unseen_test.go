package nodes_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/nodes"
)

type runnerFunc func(ctx context.Context, errand nodes.Errand) error

func (f runnerFunc) Run(ctx context.Context, errand nodes.Errand) error { return f(ctx, errand) }

// A node that does not see the files is passed over for the next one, also for work that is not repeated after a loss.
func TestBroker_UnseenFilesGoToAnotherNode(t *testing.T) {
	all := map[nodes.Group]bool{nodes.GroupProbe: true}
	states := []nodes.NodeState{
		{ID: 1, Enabled: true, Online: true, Builtin: true, Groups: all},
		{ID: 2, Priority: 20, Enabled: true, Online: true, Groups: all, MaxParallel: 1, Roots: map[int64]nodes.RootAccess{7: {Mapped: true}}},
		{ID: 3, Priority: 10, Enabled: true, Online: true, Groups: all, MaxParallel: 1, Roots: map[int64]nodes.RootAccess{7: {Mapped: true}}},
	}
	var asked []int64
	blind := []int64{2, 3}
	broker := nodes.NewBroker(func() []nodes.NodeState { return slices.Clone(states) }, func(node int64) nodes.Runner {
		return runnerFunc(func(context.Context, nodes.Errand) error {
			asked = append(asked, node)
			if slices.Contains(blind, node) {
				return nodes.ErrUnseen
			}
			return nil
		})
	})
	errand := nodes.Errand{ID: "x", Kind: nodes.KindTagsRead, Group: nodes.GroupProbe, Root: 7, Once: true}
	if err := broker.Do(t.Context(), errand); err != nil || !slices.Equal(asked, []int64{2, 3, 1}) {
		t.Fatalf("asked %v: %v", asked, err)
	}
	// The next errand starts afresh: the folder may be back.
	asked, blind = nil, nil
	if err := broker.Do(t.Context(), errand); err != nil || !slices.Equal(asked, []int64{2}) {
		t.Fatalf("afterwards asked %v: %v", asked, err)
	}
	blind = []int64{2, 3}
	if err := broker.Do(nodes.WithPlace(t.Context(), nodes.RemoteOnly), errand); !errors.Is(err, nodes.ErrNoRunner) {
		t.Fatalf("work for other nodes only: %v", err)
	}
}
