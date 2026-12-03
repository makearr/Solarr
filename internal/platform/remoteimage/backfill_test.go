package remoteimage

import (
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/platform/clock"
)

func TestBackfill_ReserveHandsOutOneStartSlotPerGapAndFallsBackToNowWhenIdle(t *testing.T) {
	fake := clock.NewFakeAtEpoch()
	backfill := &Backfill{Gap: 200 * time.Millisecond, Clock: fake}
	var waits []time.Duration
	for range 4 {
		waits = append(waits, backfill.reserve(fake.Now()))
	}
	want := []time.Duration{0, 200 * time.Millisecond, 400 * time.Millisecond, 600 * time.Millisecond}
	for i := range want {
		if waits[i] != want[i] {
			t.Errorf("slot %d waits %v, want %v", i, waits[i], want[i])
		}
	}
	fake.Advance(time.Minute)
	if wait := backfill.reserve(fake.Now()); wait != 0 {
		t.Errorf("after an idle minute the next slot waits %v, want none", wait)
	}
}
