package placement_test

import (
	"testing"

	"github.com/makearr/Solarr/internal/moving/placement"
)

func TestWritableDestination_SkipsTheReadOnlyRootAndPicksTheRoomiest(t *testing.T) {
	roots := []placement.RootCandidate{
		{RootFolderID: 1, Online: true, Writable: true, ReadOnly: true, AcceptsNew: true, FreeBytes: 900, TotalBytes: 1000},
		{RootFolderID: 2, Online: true, Writable: true, AcceptsNew: true, FreeBytes: 300, TotalBytes: 1000},
		{RootFolderID: 3, Online: true, Writable: true, AcceptsNew: true, FreeBytes: 500, TotalBytes: 1000},
		{RootFolderID: 4, Online: true, Writable: true, AcceptsNew: false, FreeBytes: 999, TotalBytes: 1000},
	}
	chosen, ok := placement.WritableDestination(roots, 100, 1)
	if !ok || chosen.RootFolderID != 3 {
		t.Errorf("destination = %+v, %v; want root 3 (1 is read only, 4 is draining)", chosen, ok)
	}
	if _, ok := placement.WritableDestination(roots, 600, 1); ok {
		t.Error("a file too big for every writable root found a destination")
	}
	if _, ok := placement.WritableDestination(roots[:1], 1, 1); ok {
		t.Error("a library with only the read-only root found a destination")
	}
}
