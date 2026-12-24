package works_test

import (
	"context"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// A small file needs the work's own running time: the type's default length clears nothing.
func TestScreenVideo_ASmallFileNeedsAKnownRunningTime(t *testing.T) {
	probe := func(context.Context, string) (mediatool.Measured, bool) {
		return mediatool.Measured{Duration: 40 * time.Minute, VideoCodec: "h264", AudioCodec: "aac"}, true
	}
	for name, tc := range map[string]struct {
		small   bool
		known   int
		refused bool
	}{
		"small, length unknown": {true, 0, true},
		"small, length known":   {true, 45, false},
		"full size, unknown":    {false, 0, false},
	} {
		got := works.ScreenVideo(t.Context(), probe, "/downloads/a.mkv", tc.small, nil, tc.known, 90) != nil
		if got != tc.refused {
			t.Errorf("%s: refused = %t, want %t", name, got, tc.refused)
		}
	}
	if works.ScreenVideo(t.Context(), nil, "/downloads/a.mkv", true, nil, 45, 90) == nil {
		t.Error("a small file nothing measured was let through")
	}
}
