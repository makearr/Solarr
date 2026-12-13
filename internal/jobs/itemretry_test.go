package jobs_test

import (
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/jobs"
)

func waitingItems(t *testing.T, retries *jobs.ItemRetries, scope string, now time.Time) []string {
	t.Helper()
	waiting, err := retries.Waiting(t.Context(), scope, now)
	if err != nil {
		t.Fatalf("Waiting: %v", err)
	}
	return slices.Sorted(maps.Keys(waiting))
}

func TestItemRetries_BackOffADayThenAWeekThenAMonthAndForgetOnSuccess(t *testing.T) {
	_, opened, fake := newQueueWithStore(t)
	retries := jobs.NewItemRetries(opened)
	const scope = "movie.artwork"
	now := fake.Now()
	day := 24 * time.Hour

	if err := retries.Failed(t.Context(), scope, []string{"a", "b"}, now); err != nil {
		t.Fatal(err)
	}
	if got := waitingItems(t, retries, scope, now.Add(day-time.Second)); !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("a second before a day: waiting = %v, want both", got)
	}
	if got := waitingItems(t, retries, scope, now.Add(day)); len(got) != 0 {
		t.Errorf("after a day: waiting = %v, want none", got)
	}
	if got := waitingItems(t, retries, "tv.artwork", now); len(got) != 0 {
		t.Errorf("another scope: waiting = %v, want none", got)
	}

	// Second failure: a week; third and later: a month.
	later := now.Add(day)
	if err := retries.Failed(t.Context(), scope, []string{"a"}, later); err != nil {
		t.Fatal(err)
	}
	if got := waitingItems(t, retries, scope, later.Add(7*day-time.Second)); !slices.Equal(got, []string{"a"}) {
		t.Errorf("before the week: waiting = %v, want a", got)
	}
	if got := waitingItems(t, retries, scope, later.Add(7*day)); len(got) != 0 {
		t.Errorf("after the week: waiting = %v, want none", got)
	}
	third := later.Add(7 * day)
	if err := retries.Failed(t.Context(), scope, []string{"a"}, third); err != nil {
		t.Fatal(err)
	}
	if got := waitingItems(t, retries, scope, third.Add(30*day-time.Second)); !slices.Equal(got, []string{"a"}) {
		t.Errorf("before the month: waiting = %v, want a", got)
	}
	fourth := third.Add(30 * day)
	if err := retries.Failed(t.Context(), scope, []string{"a"}, fourth); err != nil {
		t.Fatal(err)
	}
	if got := waitingItems(t, retries, scope, fourth.Add(30*day-time.Second)); !slices.Equal(got, []string{"a"}) {
		t.Errorf("the fourth failure still waits a month: waiting = %v, want a", got)
	}

	if err := retries.Succeeded(t.Context(), scope, []string{"a"}); err != nil {
		t.Fatal(err)
	}
	if got := waitingItems(t, retries, scope, fourth); len(got) != 0 {
		t.Errorf("after success: waiting = %v, want none", got)
	}
}
