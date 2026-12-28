package settings_test

import (
	"errors"
	"testing"

	"github.com/makearr/Solarr/internal/db/settings"
)

// The id and the built-in node are made once; a later start keeps both.
func TestEnsureIdentity(t *testing.T) {
	cache, fake := newCache(t)
	for _, id := range []string{"first", "second"} {
		if err := cache.EnsureIdentity(t.Context(), fake, id, []string{"scan", "files"}); err != nil {
			t.Fatal(err)
		}
	}
	snapshot := cache.Snapshot()
	nodes := snapshot.Nodes()
	if snapshot.InstanceID() != "first" || len(nodes) != 1 {
		t.Fatalf("id %q, nodes %+v", snapshot.InstanceID(), nodes)
	}
	one := nodes[0]
	if !one.Builtin || one.InstanceID != "first" || one.State != settings.NodeEnabled || one.Paused || one.MaxParallel != 0 ||
		len(one.Groups) != 2 || !one.Groups["scan"] || !one.Groups["files"] || one.Priority != 0 {
		t.Errorf("built-in node = %+v", one)
	}
}

// A node is pending until approved, and pending again when its id arrives with another key.
func TestRegisterNode(t *testing.T) {
	cache, fake := newCache(t)
	ctx := t.Context()
	reg := settings.NodeRegistration{InstanceID: "n1", Name: "cellar", Version: "1", KeyID: 7, Tools: map[string]string{"probe": "4"}}
	node, err := cache.RegisterNode(ctx, fake, reg)
	if err != nil {
		t.Fatal(err)
	}
	if node.State != settings.NodePending || node.Priority != settings.NewNodePriority || node.MaxParallel != 1 ||
		!node.Groups["scan"] || node.Groups["files"] || node.Groups["transcode"] || node.AllowTransfer || node.KeyID != 7 || node.Tools["probe"] != "4" {
		t.Fatalf("new node = %+v", node)
	}
	if err := cache.SetNodeState(ctx, node.ID, settings.NodeEnabled); err != nil {
		t.Fatal(err)
	}
	reg.Name, reg.Version = "renamed there", "2"
	if node, err = cache.RegisterNode(ctx, fake, reg); err != nil || node.State != settings.NodeEnabled || node.Name != "cellar" || node.Version != "2" {
		t.Fatalf("seen again = %+v, %v", node, err)
	}
	reg.KeyID = 8
	if node, err = cache.RegisterNode(ctx, fake, reg); err != nil || node.State != settings.NodePending || node.Problem != settings.ProblemNewKey {
		t.Fatalf("another key = %+v, %v", node, err)
	}
	if node, err = cache.RegisterNode(ctx, fake, reg); err != nil || node.State != settings.NodePending || node.Problem != settings.ProblemNewKey {
		t.Fatalf("asking again = %+v, %v", node, err)
	}
	if err := cache.SetNodeState(ctx, node.ID, settings.NodeEnabled); err != nil {
		t.Fatal(err)
	}
	if node, _ = cache.Snapshot().NodeByID(node.ID); node.State != settings.NodeEnabled || node.Problem != "" {
		t.Errorf("approved again = %+v", node)
	}
	if err := cache.EnsureIdentity(ctx, fake, "me", []string{"scan"}); err != nil {
		t.Fatal(err)
	}
	if _, err := cache.RegisterNode(ctx, fake, settings.NodeRegistration{InstanceID: "me", KeyID: 7}); !errors.Is(err, settings.ErrBuiltinNode) {
		t.Errorf("the instance's own id: %v", err)
	}
	builtin := cache.Snapshot().Nodes()[0]
	if err := cache.DeleteNode(ctx, builtin.ID); !errors.Is(err, settings.ErrBuiltinNode) {
		t.Errorf("deleting the built-in node: %v", err)
	}
	if err := cache.DeleteNode(ctx, node.ID); err != nil || len(cache.Snapshot().Nodes()) != 1 {
		t.Errorf("delete: %v, %+v", err, cache.Snapshot().Nodes())
	}
}

// G10: detection never replaces a folder a person set.
func TestNodePaths_AHandSetOneStays(t *testing.T) {
	cache, fake := newCache(t)
	ctx := t.Context()
	root := addRoot(t, cache, "/media/films")
	node, err := cache.RegisterNode(ctx, fake, settings.NodeRegistration{InstanceID: "n1", Name: "n", KeyID: 1})
	if err != nil {
		t.Fatal(err)
	}
	found := settings.NodePath{RootFolderID: root, Path: "/mnt/films", Source: settings.PathDetected, State: settings.PathMapped, Verified: true}
	save := func(one settings.NodePath) settings.NodePath {
		t.Helper()
		if err := cache.SaveDetectedPaths(ctx, fake, node.ID, []settings.NodePath{one}); err != nil {
			t.Fatal(err)
		}
		return cache.Snapshot().NodePaths(node.ID)[0]
	}
	if got := save(found); got.Path != "/mnt/films" || got.Source != settings.PathDetected {
		t.Fatalf("detected = %+v", got)
	}
	if err := cache.SetNodePath(ctx, node.ID, root, "/srv/films", false); err != nil {
		t.Fatal(err)
	}
	if got := save(found); got.Path != "/srv/films" || got.Source != settings.PathByHand || got.Verified {
		t.Errorf("detection replaced a hand-set folder: %+v", got)
	}
	checked := settings.NodePath{RootFolderID: root, Path: "/srv/films", Source: settings.PathByHand, Verified: true, Writable: true}
	if got := save(checked); !got.Verified || got.Path != "/srv/films" {
		t.Errorf("checked = %+v", got)
	}
	if err := cache.SetNodePath(ctx, node.ID, root, "", true); err != nil {
		t.Fatal(err)
	}
	if got := save(found); got.State != settings.PathDisabled {
		t.Errorf("detection switched a disabled folder on: %+v", got)
	}
	if err := cache.ResetNodePath(ctx, node.ID, root); err != nil {
		t.Fatal(err)
	}
	if got := save(found); got.Source != settings.PathDetected || got.Path != "/mnt/films" {
		t.Errorf("after reset = %+v", got)
	}
}

func addRoot(t *testing.T, cache *settings.Cache, path string) int64 {
	t.Helper()
	root, err := cache.CreateRootFolder(t.Context(), path, "")
	if err != nil {
		t.Fatal(err)
	}
	return root.ID
}

func TestRegisterNode_ANodeWithoutANameGetsTheLowestFreeNumber(t *testing.T) {
	cache, fake := newCache(t)
	register := func(id, name string) settings.Node {
		t.Helper()
		node, err := cache.RegisterNode(t.Context(), fake, settings.NodeRegistration{InstanceID: id, Name: name, KeyID: 1})
		if err != nil {
			t.Fatal(err)
		}
		return node
	}
	first := register("n1", "")
	second := register("n2", "")
	if named := register("n3", "cellar"); first.Name != "Worker 1" || second.Name != "Worker 2" || named.Name != "cellar" {
		t.Fatalf("names = %q %q %q", first.Name, second.Name, named.Name)
	}
	first.Name = "attic"
	if err := cache.SaveNode(t.Context(), first); err != nil {
		t.Fatal(err)
	}
	if again, next := register("n1", ""), register("n4", ""); again.Name != "attic" || next.Name != "Worker 1" {
		t.Errorf("names = %q %q, want the given name kept and the freed number used", again.Name, next.Name)
	}
}
