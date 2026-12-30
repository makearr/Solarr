package apiserver

import (
	"context"
	"log/slog"
	"testing"
	"time"
)

// A stored answer is served at once after a restart, and a computed one is stored.
func TestSlowChecks_KeepsAnswersAcrossRestarts(t *testing.T) {
	stored := time.Unix(1000, 0)
	now := time.Unix(1100, 0)
	saved := make(chan int, 1)
	checks := newSlowChecks(t.Context(), "test", slog.New(slog.DiscardHandler), func() time.Time { return now },
		func(context.Context, int64) (int, error) { return 2, nil })
	checks.load = func(context.Context, int64) (int, time.Time, bool, error) { return 1, stored, true, nil }
	checks.save = func(_ context.Context, _ int64, value int, _ time.Time) error {
		saved <- value
		return nil
	}

	answer := checks.Get(7, false)
	if !answer.Has || answer.Value != 1 || answer.At != stored || answer.Checking {
		t.Fatalf("first read = %+v, want the stored answer and no recheck", answer)
	}
	checks.Get(7, true)
	select {
	case value := <-saved:
		if value != 2 {
			t.Errorf("saved %d, want the computed 2", value)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the computed answer was never stored")
	}
}
