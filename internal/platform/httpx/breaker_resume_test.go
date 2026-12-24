package httpx_test

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

func TestBreaker_ResumeLetsOneProbeThroughAtOnce(t *testing.T) {
	recovered := 0
	fake := clock.NewFake(time.Unix(0, 0))
	breaker := httpx.NewBreaker(fake, httpx.BreakerConfig{FailureThreshold: 1, Cooldown: time.Hour, OnRecovered: func(string) { recovered++ }})
	breaker.ObserveRejected("p")
	if err := breaker.Allow("p"); !errors.Is(err, httpx.ErrCircuitOpen) {
		t.Fatalf("open = %v", err)
	}
	breaker.Resume("p")
	if got := breaker.State("p"); got.State != httpx.BreakerHalfOpen || got.KeyRejected {
		t.Errorf("resumed = %+v", got)
	}
	if err := breaker.Allow("p"); err != nil {
		t.Fatalf("the probe = %v", err)
	}
	if err := breaker.Allow("p"); !errors.Is(err, httpx.ErrCircuitOpen) {
		t.Errorf("beside the probe = %v", err)
	}
	// A probe that never comes back does not keep Resume from trying again.
	breaker.Resume("p")
	if err := breaker.Allow("p"); err != nil {
		t.Errorf("after resuming again = %v", err)
	}
	breaker.Observe("p", true)
	if recovered != 1 {
		t.Errorf("recovered = %d", recovered)
	}
	breaker.Resume("p")
	if got := breaker.State("p"); got.State != httpx.BreakerClosed {
		t.Errorf("a closed one = %+v", got)
	}
}

func TestBreaker_CountsTheRequestsOfEachHour(t *testing.T) {
	fake := clock.NewFake(time.Unix(100*3600, 0))
	breaker := httpx.NewBreaker(fake, httpx.BreakerConfig{FailureThreshold: 1, Cooldown: 48 * time.Hour})
	allow := func() { _ = breaker.Allow("p") }
	allow()
	allow()
	fake.Advance(2 * time.Hour)
	allow()
	breaker.Observe("p", false)
	allow() // refused, so not sent
	want := make([]int64, httpx.CallHours)
	want[21], want[23] = 2, 1
	if got := breaker.Calls("p"); !slices.Equal(got, want) {
		t.Errorf("calls = %v", got)
	}
	// A day on, the slots are reused and the old counts gone.
	fake.Advance(24 * time.Hour)
	if got := breaker.Calls("p"); !slices.Equal(got, make([]int64, httpx.CallHours)) {
		t.Errorf("a day later = %v", got)
	}
}
