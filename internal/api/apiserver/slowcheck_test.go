package apiserver

import (
	"context"
	"io"
	"log/slog"
	"reflect"
	"sync"
	"testing"
	"time"
)

type slowCheckProbe struct {
	mu     sync.Mutex
	now    time.Time
	calls  []int64
	active int
	most   int
	gate   chan struct{}
}

func (p *slowCheckProbe) clock() time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.now
}

func (p *slowCheckProbe) compute(_ context.Context, id int64) (string, error) {
	p.mu.Lock()
	p.calls = append(p.calls, id)
	p.active++
	p.most = max(p.most, p.active)
	p.mu.Unlock()
	<-p.gate
	p.mu.Lock()
	p.active--
	n := len(p.calls)
	p.mu.Unlock()
	return "answer " + string(rune('0'+n)), nil
}

func (p *slowCheckProbe) callsMade() []int64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]int64(nil), p.calls...)
}

func waitUntil(t *testing.T, what string, done func() bool) {
	t.Helper()
	for range 2000 {
		if done() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestSlowChecks_ReadsNeverWaitAndLibrariesComputeOneAtATime(t *testing.T) {
	probe := &slowCheckProbe{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), gate: make(chan struct{})}
	checks := newSlowChecks(context.Background(), "test", slog.New(slog.NewTextHandler(io.Discard, nil)), probe.clock, probe.compute)

	first := checks.Get(1, false)
	if want := (slowCheckAnswer[string]{Checking: true}); first != want {
		t.Fatalf("first read = %+v, want %+v", first, want)
	}
	if second := checks.Get(2, false); !second.Checking || second.Has {
		t.Fatalf("second library = %+v, want checking without a value", second)
	}
	waitUntil(t, "the first computation to start", func() bool { return len(probe.callsMade()) == 1 })
	probe.gate <- struct{}{}
	waitUntil(t, "the first answer", func() bool { return checks.Get(1, false).Has })
	probe.gate <- struct{}{}
	waitUntil(t, "the second answer", func() bool { return checks.Get(2, false).Has })

	if got, want := probe.callsMade(), []int64{1, 2}; !reflect.DeepEqual(got, want) {
		t.Errorf("computed %v, want %v", got, want)
	}
	if probe.most != 1 {
		t.Errorf("%d computations ran at once, want 1", probe.most)
	}
	if got, want := checks.Get(1, false), (slowCheckAnswer[string]{Value: "answer 1", At: probe.now, Has: true}); got != want {
		t.Errorf("fresh read = %+v, want %+v", got, want)
	}
	if got := probe.callsMade(); len(got) != 2 {
		t.Errorf("a fresh read computed again: %v", got)
	}
}

func TestSlowChecks_AStaleAnswerIsServedWhileANewOneComputes(t *testing.T) {
	probe := &slowCheckProbe{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), gate: make(chan struct{})}
	checks := newSlowChecks(context.Background(), "test", slog.New(slog.NewTextHandler(io.Discard, nil)), probe.clock, probe.compute)
	checks.Get(1, false)
	probe.gate <- struct{}{}
	waitUntil(t, "the first answer", func() bool { return checks.Get(1, false).Has })

	probe.mu.Lock()
	probe.now = probe.now.Add(slowCheckStale + time.Minute)
	probe.mu.Unlock()
	stale := checks.Get(1, false)
	if !stale.Has || stale.Value != "answer 1" || !stale.Checking {
		t.Fatalf("stale read = %+v, want the old answer while checking", stale)
	}
	probe.gate <- struct{}{}
	waitUntil(t, "the recomputed answer", func() bool { return checks.Get(1, false).Value == "answer 2" })
}

func TestSlowChecks_EditChangesWhatIsCached(t *testing.T) {
	probe := &slowCheckProbe{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), gate: make(chan struct{})}
	checks := newSlowChecks(context.Background(), "test", slog.New(slog.NewTextHandler(io.Discard, nil)), probe.clock, probe.compute)
	checks.Get(1, false)
	probe.gate <- struct{}{}
	waitUntil(t, "the first answer", func() bool { return checks.Get(1, false).Has })
	checks.Edit(func(value *string) { *value += " edited" })
	if got := checks.Get(1, false).Value; got != "answer 1 edited" {
		t.Errorf("value = %q, want the edit", got)
	}
}
