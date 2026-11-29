package transcode

import (
	"strings"
	"testing"
)

func TestIdetCounts_AndVerdict(t *testing.T) {
	frames := func(tff, progressive int) string {
		return strings.Repeat("frame:0 pts:0\nlavfi.idet.multiple.current_frame=tff\n", tff) +
			strings.Repeat("frame:1 pts:1\nlavfi.idet.multiple.current_frame=progressive\n", progressive) +
			"lavfi.idet.multiple.current_frame=undetermined\n"
	}
	interlaced, progressive := IdetCounts(frames(40, 200))
	if interlaced != 40 || progressive != 200 {
		t.Fatalf("counts = %d, %d; want 40, 200", interlaced, progressive)
	}
	for _, tc := range []struct {
		interlaced, progressive int
		want                    bool
	}{{40, 200, true}, {10, 90, true}, {9, 20, false}, {20, 400, false}, {0, 250, false}} {
		if got := IdetVerdict(tc.interlaced, tc.progressive); got != tc.want {
			t.Errorf("IdetVerdict(%d, %d) = %v, want %v", tc.interlaced, tc.progressive, got, tc.want)
		}
	}
}
