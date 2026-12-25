package httpx_test

import (
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

func TestSetDivisorsSplitsThePace(t *testing.T) {
	start := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	wall := clock.NewFake(start)
	limiter := httpx.NewLimiter(wall, httpx.Config{Providers: map[string]httpx.Limits{"one": {MinInterval: time.Second}}}, nil)
	gap := func() time.Duration {
		t.Helper()
		for range 2 {
			done := make(chan error, 1)
			before := wall.Now()
			go func() {
				release, err := limiter.Acquire(t.Context(), "one")
				if err == nil {
					release()
				}
				done <- err
			}()
			for waiting := true; waiting; {
				select {
				case err := <-done:
					if err != nil {
						t.Fatal(err)
					}
					waiting = false
				default:
					wall.Advance(100 * time.Millisecond)
					time.Sleep(time.Millisecond)
				}
			}
			start = before
		}
		return wall.Now().Sub(start)
	}

	alone := gap()
	limiter.SetDivisors(map[string]int{"one": 3})
	shared := gap()
	limiter.SetDivisors(nil)
	again := gap()
	if alone >= 2*time.Second || shared < 3*time.Second || shared >= 4*time.Second || again >= 2*time.Second {
		t.Fatalf("gaps %v, %v and %v: want about 1s, 3s and 1s", alone, shared, again)
	}
}
