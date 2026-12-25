package nodes_test

import (
	"testing"

	"github.com/makearr/Solarr/internal/nodes"
)

// A copy needs both of its roots on the node, the one it reads from only to read.
func TestAssign_ASecondRootMustBeThereToo(t *testing.T) {
	writable := nodes.RootAccess{Mapped: true, Writable: true}
	errand := nodes.Errand{ID: "copy", Group: nodes.GroupFiles, Root: 1, Also: 2, NeedsWrite: true}
	node := nodes.NodeState{ID: 3, Enabled: true, Online: true, Groups: map[nodes.Group]bool{nodes.GroupFiles: true}}
	for name, one := range map[string]struct {
		also nodes.RootAccess
		want int
	}{"both": {writable, 1}, "missing": {nodes.RootAccess{}, 0}, "read only": {nodes.RootAccess{Mapped: true}, 1}} {
		node.Roots = map[int64]nodes.RootAccess{1: writable, 2: one.also}
		if got := nodes.Assign([]nodes.Errand{errand}, []nodes.NodeState{node}); len(got) != one.want {
			t.Errorf("%s: assignments = %+v, want %d", name, got, one.want)
		}
	}
}
