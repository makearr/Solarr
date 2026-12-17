package settings

import "testing"

func TestPoolSizeDefaultsAndRejectsOutOfRange(t *testing.T) {
	empty := &Snapshot{policy: map[string]string{}}
	if got := empty.PoolSize("scan"); got != 4 || empty.PoolSizeStored("scan") {
		t.Fatalf("empty snapshot: scan %d stored %v, want the default 4 unstored", got, empty.PoolSizeStored("scan"))
	}
	for stored, want := range map[string]int{"8": 8, "0": 4, "33": 4, "x": 4} {
		if got := (&Snapshot{policy: map[string]string{"scheduler.pool.scan": stored}}).PoolSize("scan"); got != want {
			t.Errorf("stored %q: %d, want %d", stored, got, want)
		}
	}
}
