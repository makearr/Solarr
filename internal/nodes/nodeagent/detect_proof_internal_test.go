package nodeagent

import (
	"context"
	"io"
	"testing"

	"github.com/makearr/Solarr/internal/api/apiclient/gen"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// A folder found by its content alone may be a copy: it is read, never written, unless a person set it.
func TestDetect_WritesOnlyWhereProven(t *testing.T) {
	disk := fsx.NewOS()
	shelf := t.TempDir()
	put := func(name, content string) {
		t.Helper()
		file, err := disk.Create(shelf + "/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(file, content); err != nil {
			t.Fatal(err)
		}
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
	}
	put("a.flac", "x")
	m := &master{agent: &Agent{config: Config{
		FS: disk, Clock: clock.NewSystem(), BinDir: "bin", Hash: func(fsx.FS, string, int64) (string, error) { return "h", nil },
	}}}
	root := gen.NodeRoot{RootFolderId: 1, Path: shelf, Writable: true, Samples: []gen.NodeSample{{RelPath: "a.flac", SizeBytes: 1, QuickHash: "h"}}}
	look := func(byHand ...gen.NodeMapping) gen.NodeFinding {
		t.Helper()
		findings, err := m.detect(context.Background(), []gen.NodeRoot{root}, byHand)
		if err != nil || len(findings) != 1 {
			t.Fatal(findings, err)
		}
		findings[0].Local = false
		return findings[0]
	}
	mapped := gen.NodeFinding{RootFolderId: 1, State: gen.NodeFindingStateMapped, Path: shelf}
	if got := look(); got != mapped {
		t.Errorf("the owner wrote no proof: %+v", got)
	}
	byHand := mapped
	byHand.Manual, byHand.Writable = true, true
	if got := look(gen.NodeMapping{RootFolderId: 1, Path: shelf}); got != byHand {
		t.Errorf("by hand: %+v", got)
	}
	put(".solarr-same-folder-1-x", "token")
	root.Proof = &gen.SameFolderProof{Name: ".solarr-same-folder-1-x", Content: "token"}
	proven := mapped
	proven.Verified, proven.Writable = true, true
	if got := look(); got != proven {
		t.Errorf("proven: %+v", got)
	}
}
