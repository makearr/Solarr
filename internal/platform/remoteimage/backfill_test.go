package remoteimage

import (
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/platform/clock"
)

func TestBackfill_ReserveHandsOutOneSlotPerHostGapAndHostsDoNotShareThem(t *testing.T) {
	fake := clock.NewFakeAtEpoch()
	backfill := &Backfill{Clock: fake, GapFor: func(host string) time.Duration {
		if host == "slow.example" {
			return time.Second
		}
		return 200 * time.Millisecond
	}}
	var fast, slow []time.Duration
	for range 3 {
		fast = append(fast, backfill.reserve("fast.example", fake.Now()))
		slow = append(slow, backfill.reserve("slow.example", fake.Now()))
	}
	wantFast := []time.Duration{0, 200 * time.Millisecond, 400 * time.Millisecond}
	wantSlow := []time.Duration{0, time.Second, 2 * time.Second}
	for i := range wantFast {
		if fast[i] != wantFast[i] || slow[i] != wantSlow[i] {
			t.Errorf("slot %d: fast waits %v slow waits %v, want %v and %v", i, fast[i], slow[i], wantFast[i], wantSlow[i])
		}
	}
	fake.Advance(time.Minute)
	if wait := backfill.reserve("fast.example", fake.Now()); wait != 0 {
		t.Errorf("after an idle minute the next slot waits %v, want none", wait)
	}
}

func TestHostOf(t *testing.T) {
	if got := HostOf("https://Image.TMDB.org/t/p/a.jpg"); got != "image.tmdb.org" {
		t.Errorf("HostOf = %q", got)
	}
	if got := HostOf("::bad"); got != "" {
		t.Errorf("HostOf of a bad address = %q, want empty", got)
	}
}
