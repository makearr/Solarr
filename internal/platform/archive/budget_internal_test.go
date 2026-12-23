package archive

import (
	"errors"
	"testing"
)

// The room on the disk is looked at again while a large archive is written, not only before it starts.
func TestBudget_StopsWhenTheDiskFillsUp(t *testing.T) {
	full := errors.New("disk full")
	looks := 0
	b := &budget{limits: Limits{MaxTotalBytes: 10 * spaceCheckBytes}, checkSpace: func() error {
		if looks++; looks == 2 {
			return full
		}
		return nil
	}}
	for part := 1; part <= 3; part++ {
		if err := b.addBytes(spaceCheckBytes / 2); err != nil {
			t.Fatalf("addBytes, part %d: %v", part, err)
		}
	}
	if err := b.addBytes(spaceCheckBytes / 2); !errors.Is(err, full) {
		t.Errorf("addBytes = %v, want the space check's error", err)
	}
}
