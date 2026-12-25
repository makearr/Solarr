package app

import (
	"context"
	"testing"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/nodes"
	"github.com/makearr/Solarr/internal/nodes/hub"
)

// A node is never given a change to a root folder this instance may not write: its own guard does not reach there.
func TestRemoteState_ALockedRootTakesNoChangeOnANode(t *testing.T) {
	folders := []settings.RootFolder{{ID: 1}, {ID: 2, ReadOnly: true}}
	row := settings.Node{ID: 2, State: settings.NodeEnabled, Groups: map[string]bool{string(nodes.GroupFiles): true}}
	paths := []settings.NodePath{{RootFolderID: 1, State: settings.PathMapped, Writable: true}, {RootFolderID: 2, State: settings.PathMapped, Writable: true}}
	status := hub.Status{Presence: nodes.Online, Ready: true}
	for name, c := range map[string]struct {
		readOnlyMode bool
		root         int64
		reachesNode  bool
	}{"writable": {false, 1, true}, "read-only folder": {false, 2, false}, "read-only mode": {true, 1, false}} {
		state := remoteState(row, paths, status, 0, map[string]string{}, lockedOf(folders, c.readOnlyMode))
		var ran int64
		broker := nodes.NewBroker(func() []nodes.NodeState {
			return []nodes.NodeState{{ID: 1, Builtin: true, Online: true, Enabled: true, Priority: -1, Groups: map[nodes.Group]bool{nodes.GroupFiles: true}}, state}
		}, func(node int64) nodes.Runner { ran = node; return nodes.Local{} })
		err := broker.Do(t.Context(), nodes.Errand{ID: "a", Group: nodes.GroupFiles, Root: c.root, NeedsWrite: true, Run: func(context.Context) error { return nil }})
		if err != nil || (ran == 2) != c.reachesNode {
			t.Errorf("%s: ran on node %d, %v", name, ran, err)
		}
	}
}
