package scan

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/nodes"
)

// Directories are identified side by side, but the cursor only ever moves in walk order.
func TestPipeline_ObservesConcurrentlyAndAdvancesInOrder(t *testing.T) {
	var running, peak atomic.Int32
	var mu sync.Mutex
	var advanced []string
	flow := pipeline{
		work: t.Context(),
		observe: func(_ context.Context, batch Batch) error {
			now := running.Add(1)
			for {
				old := peak.Load()
				if now <= old || peak.CompareAndSwap(old, now) {
					break
				}
			}
			// Earlier directories take longer, so they finish after later ones.
			delay := time.Duration(10-len(batch.Directory)) * 5 * time.Millisecond
			time.Sleep(delay)
			running.Add(-1)
			return nil
		},
		advance: func(_ context.Context, directory string, _ int64) error {
			mu.Lock()
			defer mu.Unlock()
			advanced = append(advanced, directory)
			return nil
		},
	}
	var want []string
	for i := 1; i <= 9; i++ {
		directory := fmt.Sprintf("%0*d", i, 0)
		want = append(want, directory)
		if err := flow.submit(t.Context(), Batch{Directory: directory}); err != nil {
			t.Fatalf("submit: %v", err)
		}
	}
	if err := flow.wait(t.Context()); err != nil {
		t.Fatalf("wait: %v", err)
	}
	if !slices.Equal(advanced, want) {
		t.Errorf("advanced %q, want %q", advanced, want)
	}
	if got := peak.Load(); got < 2 || got > observeConcurrency {
		t.Errorf("peak concurrency %d, want 2..%d", got, observeConcurrency)
	}
}

// A failed directory stops the cursor before it: a restart repeats it and what followed.
func TestPipeline_AFailureStopsTheCursorBeforeIt(t *testing.T) {
	var advanced []string
	failure := errors.New("provider down")
	flow := pipeline{
		work: t.Context(),
		observe: func(_ context.Context, batch Batch) error {
			if batch.Directory == "c" {
				return failure
			}
			return nil
		},
		advance: func(_ context.Context, directory string, _ int64) error {
			advanced = append(advanced, directory)
			return nil
		},
	}
	var submitErr error
	for _, directory := range []string{"a", "b", "c", "d", "e", "f", "g"} {
		if submitErr = flow.submit(t.Context(), Batch{Directory: directory}); submitErr != nil {
			break
		}
	}
	err := flow.wait(t.Context())
	if !errors.Is(err, failure) && !errors.Is(submitErr, failure) {
		t.Errorf("errors %v / %v, want the failure", submitErr, err)
	}
	if !slices.Equal(advanced, []string{"a", "b"}) {
		t.Errorf("advanced %q, want only a and b", advanced)
	}
}

// A slow directory holds only its own slot: the ones after it keep being observed while the
// cursor waits for it.
func TestPipeline_ASlowDirectoryDoesNotIdleTheOtherSlots(t *testing.T) {
	later := 2 * observeConcurrency
	var observed atomic.Int32
	release := make(chan struct{})
	var advanced []string
	flow := pipeline{
		work: t.Context(),
		observe: func(_ context.Context, batch Batch) error {
			if batch.Directory == "slow" {
				<-release
				return nil
			}
			if int(observed.Add(1)) == later {
				close(release)
			}
			return nil
		},
		advance: func(_ context.Context, directory string, _ int64) error {
			advanced = append(advanced, directory)
			return nil
		},
	}
	done := make(chan error, 1)
	go func() {
		want := []string{"slow"}
		if err := flow.submit(t.Context(), Batch{Directory: "slow"}); err != nil {
			done <- err
			return
		}
		for i := range later {
			directory := fmt.Sprintf("d%02d", i)
			want = append(want, directory)
			if err := flow.submit(t.Context(), Batch{Directory: directory}); err != nil {
				done <- err
				return
			}
		}
		if err := flow.wait(t.Context()); err != nil {
			done <- err
			return
		}
		if !slices.Equal(advanced, want) {
			done <- fmt.Errorf("advanced %q, want %q", advanced, want)
			return
		}
		done <- nil
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("stalled behind the slow directory after %d others", observed.Load())
	}
}

// A directory's partial batches count when the cursor finally passes it.
func TestPipeline_CountsPartialBatchesWhenTheCursorPassesThem(t *testing.T) {
	var counted []int64
	flow := pipeline{
		work:    t.Context(),
		observe: func(context.Context, Batch) error { return nil },
		advance: func(_ context.Context, _ string, files int64) error { counted = append(counted, files); return nil },
	}
	ctx := t.Context()
	for _, batch := range []Batch{
		{Directory: "a", Partial: true, Files: make([]Found, 2)},
		{Directory: "a", Files: make([]Found, 1)},
		{Directory: "b", Files: make([]Found, 4)},
	} {
		if err := flow.submit(ctx, batch); err != nil {
			t.Fatal(err)
		}
	}
	if err := flow.wait(ctx); err != nil {
		t.Fatal(err)
	}
	if len(counted) != 2 || counted[0] != 3 || counted[1] != 4 {
		t.Errorf("counted = %v, want [3 4]", counted)
	}
}

// A panic while identifying a directory fails the slice like any error, and the cursor stays before it (RACE-3).
func TestPipeline_APanicIsTheDirectorysFailureNotTheProcesss(t *testing.T) {
	var advanced []string
	flow := pipeline{
		work: t.Context(),
		observe: func(_ context.Context, batch Batch) error {
			if batch.Directory == "b" {
				panic("provider answer broke the parser")
			}
			return nil
		},
		advance: func(_ context.Context, directory string, _ int64) error {
			advanced = append(advanced, directory)
			return nil
		},
	}
	for _, directory := range []string{"a", "b", "c"} {
		if err := flow.submit(t.Context(), Batch{Directory: directory}); err != nil {
			break
		}
	}
	if err := flow.wait(t.Context()); err == nil {
		t.Fatal("wait = nil, want the panic as an error")
	}
	if !slices.Equal(advanced, []string{"a"}) {
		t.Errorf("advanced %q, want only the directory before the panic", advanced)
	}
}

// A slice that ends starts nothing new, but what it began is finished under the job's context and the cursor passes it.
func TestPipeline_AnEndedSliceFinishesWhatItBegan(t *testing.T) {
	walk, endSlice := context.WithCancel(t.Context())
	var advanced []string
	var cancelled atomic.Bool
	release := make(chan struct{})
	flow := pipeline{
		work: t.Context(),
		observe: func(ctx context.Context, _ Batch) error {
			<-release
			cancelled.Store(ctx.Err() != nil)
			return nil
		},
		advance: func(ctx context.Context, directory string, _ int64) error {
			advanced = append(advanced, directory)
			return ctx.Err()
		},
	}
	if err := flow.submit(walk, Batch{Directory: "a"}); err != nil {
		t.Fatalf("submit: %v", err)
	}
	endSlice()
	if err := flow.submit(walk, Batch{Directory: "b"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("submit after the slice = %v, want it refused", err)
	}
	close(release)
	if err := flow.wait(t.Context()); err != nil {
		t.Fatalf("wait: %v", err)
	}
	if cancelled.Load() || !slices.Equal(advanced, []string{"a"}) {
		t.Errorf("cancelled = %v, advanced %q, want the begun directory finished and passed", cancelled.Load(), advanced)
	}
}

// Other nodes' room is added to this machine's own eight.
func TestPipeline_ReadsMoreWhereOtherNodesHelp(t *testing.T) {
	const extra = 5
	var running atomic.Int32
	release := make(chan struct{})
	flow := pipeline{
		work:  t.Context(),
		extra: func() int { return extra },
		observe: func(context.Context, Batch) error {
			if running.Add(1) == observeConcurrency+extra {
				close(release)
			}
			select {
			case <-release:
				return nil
			case <-time.After(10 * time.Second):
				return errors.New("never that many at once")
			}
		},
		advance: func(context.Context, string, int64) error { return nil },
	}
	for index := range observeConcurrency + extra {
		if err := flow.submit(t.Context(), Batch{Directory: fmt.Sprint(index)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := flow.wait(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// Tag reads run eight at once here plus what the other nodes have room for.
func TestJob_SharedReadsUseEverySlot(t *testing.T) {
	const extra = 3
	job := &Job{slots: func(nodes.Group, int64) (bool, int) { return true, extra }}
	var running atomic.Int32
	release := make(chan struct{})
	var group sync.WaitGroup
	for range observeConcurrency + extra {
		group.Go(func() {
			err := job.shared(t.Context(), 1, func(context.Context) error {
				if running.Add(1) == observeConcurrency+extra {
					close(release)
				}
				select {
				case <-release:
					return nil
				case <-time.After(10 * time.Second):
					return errors.New("never that many at once")
				}
			})
			if err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
}
