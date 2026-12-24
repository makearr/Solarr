package settings_test

import (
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
