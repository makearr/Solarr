package jobs_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/iogate"
)

func quietLogger() *slog.Logger { return slog.New(slog.DiscardHandler) }

func newExecutor(t *testing.T, queue *jobs.Queue, cl *clock.Fake, mode jobs.Mode) *jobs.Executor {
	t.Helper()
	return jobs.NewExecutor(queue, cl, jobs.ExecutorConfig{
		Owner: "worker-1", Mode: mode, LeaseTTL: time.Minute, Logger: quietLogger(),
	})
}

func TestExecute_RunsAHandlerAndRecordsSuccess(t *testing.T) {
	queue, fake := newQueue(t)
	executor := newExecutor(t, queue, fake, jobs.ModeNormal)

	var ran bool
	executor.Handle(typeBackup, jobs.HandlerFunc(func(context.Context, jobs.Job) error {
		ran = true
		return nil
	}))

	enqueued := mustEnqueue(t, queue, jobs.Request{Type: typeBackup})
	executor.Execute(t.Context(), claimOne(t, queue, jobs.PoolMaintenance, "worker-1"))

	if !ran {
		t.Fatal("the handler did not run")
	}
	finished, err := queue.Get(t.Context(), enqueued.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if finished.State != jobs.StateSucceeded {
		t.Errorf("State = %q, want SUCCEEDED", finished.State)
	}
}

// A long sweep yields its one-slot pool: it succeeds, and its continuation runs after the job
// that was already waiting rather than ahead of it.
func TestExecute_AYieldedJobContinuesBehindTheWaitingOnes(t *testing.T) {
	queue, fake := newQueue(t)
	executor := newExecutor(t, queue, fake, jobs.ModeNormal)
	executor.Handle(typeBackup, jobs.HandlerFunc(func(context.Context, jobs.Job) error {
		return fmt.Errorf("probe: 2 minutes spent: %w", jobs.ErrYield)
	}))

	sweep := mustEnqueue(t, queue, jobs.Request{Type: typeBackup, ActionKey: "sweep", Payload: []byte(`{"root":1}`)})
	fake.Advance(time.Second)
	waiting := mustEnqueue(t, queue, jobs.Request{Type: typeBackup, ActionKey: "waiting"})
	fake.Advance(time.Second)
	executor.Execute(t.Context(), claimOne(t, queue, jobs.PoolMaintenance, "worker-1"))

	finished, err := queue.Get(t.Context(), sweep.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if finished.State != jobs.StateSucceeded {
		t.Errorf("yielded job state = %q, want SUCCEEDED", finished.State)
	}
	next := claimOne(t, queue, jobs.PoolMaintenance, "worker-1")
	if next.ID != waiting.ID {
		t.Fatalf("claimed job %d next, want the waiting job %d", next.ID, waiting.ID)
	}
	continuation := claimOne(t, queue, jobs.PoolMaintenance, "worker-1")
	if continuation.ActionKey != "sweep" || string(continuation.Payload) != `{"root":1}` || continuation.ID == sweep.ID {
		t.Errorf("continuation = %+v, want a new job carrying the sweep's key and payload", continuation)
	}
}

func TestExecute_RecordsAFailure(t *testing.T) {
	queue, fake := newQueue(t)
	executor := newExecutor(t, queue, fake, jobs.ModeNormal)
	executor.Handle(typeImport, jobs.HandlerFunc(func(context.Context, jobs.Job) error {
		return jobs.Terminalf("import.run", "", errors.New("no media files"))
	}))

	enqueued := mustEnqueue(t, queue, jobs.Request{Type: typeImport})
	executor.Execute(t.Context(), claimOne(t, queue, jobs.PoolImport, "worker-1"))

	failed, err := queue.Get(t.Context(), enqueued.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if failed.State != jobs.StateFailed {
		t.Errorf("State = %q, want FAILED", failed.State)
	}
	if failed.LastError == "" {
		t.Error("LastError is empty")
	}
}

// A panic is a programming error, so it fails the job rather than the process,
// and it is fatal: retrying could only reproduce it.
func TestExecute_RecoversFromAPanic(t *testing.T) {
	queue, fake := newQueue(t)
	executor := newExecutor(t, queue, fake, jobs.ModeNormal)
	executor.Handle(typeImport, jobs.HandlerFunc(func(context.Context, jobs.Job) error {
		var nothing *struct{ field int }
		return errors.New(string(rune(nothing.field))) // nil dereference
	}))

	enqueued := mustEnqueue(t, queue, jobs.Request{Type: typeImport})
	executor.Execute(t.Context(), claimOne(t, queue, jobs.PoolImport, "worker-1"))

	failed, err := queue.Get(t.Context(), enqueued.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if failed.State != jobs.StateFailed {
		t.Errorf("State = %q after a panic, want FAILED", failed.State)
	}
	if failed.Attempts != 1 {
		t.Errorf("Attempts = %d; a panic is fatal and must not consume retries", failed.Attempts)
	}
}

// ADR-20: the executor refuses mutating job types, and it is checked here and nowhere else,
// because a flag consulted throughout the codebase guarantees a missed check (Invariant 31).
func TestExecute_RefusesAMutatingJobInObserveMode(t *testing.T) {
	queue, fake := newQueue(t)
	executor := newExecutor(t, queue, fake, jobs.ModeObserve)

	var ran bool
	executor.Handle(typeImport, jobs.HandlerFunc(func(context.Context, jobs.Job) error {
		ran = true
		return nil
	}))

	enqueued := mustEnqueue(t, queue, jobs.Request{Type: typeImport}) // mutating
	executor.Execute(t.Context(), claimOne(t, queue, jobs.PoolImport, "worker-1"))

	if ran {
		t.Fatal("a mutating handler ran in observe mode")
	}
	refused, err := queue.Get(t.Context(), enqueued.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if refused.State != jobs.StateCancelled {
		t.Errorf("State = %q, want CANCELLED", refused.State)
	}
	if refused.LastError == "" {
		t.Error("the refusal was not recorded; a job that vanished must explain itself")
	}
	if refused.Attempts != 0 {
		t.Errorf("Attempts = %d; a refused job must leave no trace of having run", refused.Attempts)
	}
}

func TestExecute_RunsNonMutatingJobsInObserveMode(t *testing.T) {
	queue, fake := newQueue(t)
	executor := newExecutor(t, queue, fake, jobs.ModeObserve)

	var ran bool
	executor.Handle(typeBackup, jobs.HandlerFunc(func(context.Context, jobs.Job) error {
		ran = true
		return nil
	}))

	// Observe mode still scans and reports; only mutation is refused.
	mustEnqueue(t, queue, jobs.Request{Type: typeBackup})
	executor.Execute(t.Context(), claimOne(t, queue, jobs.PoolMaintenance, "worker-1"))

	if !ran {
		t.Error("a non-mutating job was refused in observe mode")
	}
}

func TestExecute_ShadowModeAlsoRefusesMutation(t *testing.T) {
	queue, fake := newQueue(t)
	executor := newExecutor(t, queue, fake, jobs.ModeShadow)
	executor.Handle(typeImport, jobs.HandlerFunc(func(context.Context, jobs.Job) error {
		t.Error("a mutating handler ran in shadow mode")
		return nil
	}))

	mustEnqueue(t, queue, jobs.Request{Type: typeImport})
	executor.Execute(t.Context(), claimOne(t, queue, jobs.PoolImport, "worker-1"))
}

// A wiring mistake, so it fails fatally rather than retrying five times.
func TestExecute_MissingHandlerFailsFatally(t *testing.T) {
	queue, fake := newQueue(t)
	executor := newExecutor(t, queue, fake, jobs.ModeNormal)

	enqueued := mustEnqueue(t, queue, jobs.Request{Type: typeBackup})
	executor.Execute(t.Context(), claimOne(t, queue, jobs.PoolMaintenance, "worker-1"))

	failed, err := queue.Get(t.Context(), enqueued.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if failed.State != jobs.StateFailed {
		t.Errorf("State = %q, want FAILED", failed.State)
	}
	if failed.Attempts != 1 {
		t.Errorf("Attempts = %d, want 1 rather than the full retry budget", failed.Attempts)
	}
}

// A worker whose lease was reaped must stop, rather than keep working on a job
// that now belongs to someone else.
func TestExecute_StopsWhenTheLeaseIsLost(t *testing.T) {
	queue, fake := newQueue(t)
	executor := jobs.NewExecutor(queue, fake, jobs.ExecutorConfig{
		Owner: "slow-worker", Mode: jobs.ModeNormal, LeaseTTL: 30 * time.Second, Logger: quietLogger(),
	})

	started := make(chan struct{})
	stopped := make(chan struct{})
	executor.Handle(typeBackup, jobs.HandlerFunc(func(ctx context.Context, _ jobs.Job) error {
		close(started)
		<-ctx.Done() // the renewal loop cancels this when the lease is lost
		close(stopped)
		return ctx.Err()
	}))

	mustEnqueue(t, queue, jobs.Request{Type: typeBackup})
	claimed := claimOneWithTTL(t, queue, jobs.PoolMaintenance, "slow-worker", 30*time.Second)

	go executor.Execute(context.Background(), claimed)
	<-started

	// Expire the lease, reap it, and tick renewals until one discovers the loss; the
	// renewal timer may or may not be registered yet, so no single Advance is awaited.
	deadline := time.After(5 * time.Second)
	for {
		fake.Advance(time.Minute)
		if _, err := queue.ReclaimExpired(context.Background()); err != nil {
			t.Fatalf("ReclaimExpired: %v", err)
		}
		select {
		case <-stopped:
			return
		case <-deadline:
			t.Fatal("the handler was not cancelled after its lease was reclaimed")
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func TestExecute_RenewsTheLeaseWhileRunning(t *testing.T) {
	queue, fake := newQueue(t)
	executor := jobs.NewExecutor(queue, fake, jobs.ExecutorConfig{
		Owner: "worker-1", Mode: jobs.ModeNormal, LeaseTTL: 30 * time.Second, Logger: quietLogger(),
	})

	release := make(chan struct{})
	started := make(chan struct{})
	executor.Handle(typeBackup, jobs.HandlerFunc(func(context.Context, jobs.Job) error {
		close(started)
		<-release
		return nil
	}))

	enqueued := mustEnqueue(t, queue, jobs.Request{Type: typeBackup})
	// The same TTL the executor renews with, as the dispatcher uses in
	// production: claiming with a longer one would make renewal shorten it.
	claimed := claimOneWithTTL(t, queue, jobs.PoolMaintenance, "worker-1", 30*time.Second)

	done := make(chan struct{})
	go func() {
		executor.Execute(context.Background(), claimed)
		close(done)
	}()
	<-started

	before, err := queue.Get(context.Background(), enqueued.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}

	fake.BlockUntilWaiters(1)
	fake.Advance(10 * time.Second) // one renewal interval

	// Renewal has to actually extend the lease, or a long job is reaped out
	// from under itself.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		after, err := queue.Get(context.Background(), enqueued.ID)
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		if after.LeaseExpiresAt.After(before.LeaseExpiresAt) {
			close(release)
			<-done
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	close(release)
	<-done
	t.Error("the lease was never extended while the job ran")
}

func TestExecute_AShutdownGivesTheAttemptBack(t *testing.T) {
	queue, fake := newQueue(t)
	executor := newExecutor(t, queue, fake, jobs.ModeNormal)
	ctx, stop := context.WithCancel(t.Context())
	executor.Handle(typeBackup, jobs.HandlerFunc(func(run context.Context, _ jobs.Job) error {
		stop()
		return fmt.Errorf("scan: %w", run.Err())
	}))

	enqueued := mustEnqueue(t, queue, jobs.Request{Type: typeBackup})
	executor.Execute(ctx, claimOne(t, queue, jobs.PoolMaintenance, "worker-1"))

	released, err := queue.Get(t.Context(), enqueued.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if released.State != jobs.StatePending || released.Attempts != 0 {
		t.Errorf("after a shutdown: state %q, attempts %d; want PENDING with 0", released.State, released.Attempts)
	}
}

type recordingGate struct {
	events *[]string
}

func (g recordingGate) TurnsFor(jobs.Job) iogate.Turns { return g }

func (g recordingGate) AcquirePaths(_ context.Context, _ string, paths []string) (func(), error) {
	*g.events = append(*g.events, fmt.Sprint("turn", paths))
	return func() { *g.events = append(*g.events, "turn over") }, nil
}

func TestOnDisk_AJobWaitsForTheDisksOfOneBatchAndOutsideTheExecutorJustRuns(t *testing.T) {
	queue, fake := newQueue(t)
	var events []string
	executor := jobs.NewExecutor(queue, fake, jobs.ExecutorConfig{
		Owner: "worker-1", LeaseTTL: time.Minute, Logger: quietLogger(), DiskGate: recordingGate{events: &events},
	})
	executor.Handle(typeBackup, jobs.HandlerFunc(func(ctx context.Context, _ jobs.Job) error {
		return iogate.OnDisk(ctx, "", []string{"/b", "/a"}, func() error { events = append(events, "batch"); return nil })
	}))
	mustEnqueue(t, queue, jobs.Request{Type: typeBackup})
	executor.Execute(t.Context(), claimOne(t, queue, jobs.PoolMaintenance, "worker-1"))
	if got := fmt.Sprint(events); got != "[turn[/a /b] batch turn over]" {
		t.Fatalf("events = %s, want the batch inside its turn, paths sorted", got)
	}

	ran := false
	if err := iogate.OnDisk(t.Context(), "", []string{"/a"}, func() error { ran = true; return nil }); err != nil || !ran {
		t.Fatalf("outside the executor: ran %v err %v, want it to just run", ran, err)
	}
}

type fixedWatchdog jobs.StallPolicy

func (w fixedWatchdog) StallPolicy(jobs.Job) (jobs.StallPolicy, bool) {
	return jobs.StallPolicy(w), true
}

// runHungJob runs a job whose handler does what handler says, on a fake clock the test advances in 15-second steps.
func runHungJob(t *testing.T, policy jobs.StallPolicy, handler jobs.HandlerFunc, quietFor time.Duration, afterAdvance func()) (jobs.Job, *clock.Fake, time.Time) {
	t.Helper()
	queue, fake := newQueue(t)
	running := jobs.NewRunning(fake)
	executor := jobs.NewExecutor(queue, fake, jobs.ExecutorConfig{
		Owner: "worker-1", LeaseTTL: 24 * time.Hour, Logger: quietLogger(), Running: running, Watchdog: fixedWatchdog(policy),
	})
	executor.Handle(typeBackup, handler)
	enqueued := mustEnqueue(t, queue, jobs.Request{Type: typeBackup})
	claimed := claimOne(t, queue, jobs.PoolMaintenance, "worker-1")
	finished := make(chan struct{})
	go func() { executor.Execute(t.Context(), claimed); close(finished) }()
	// Let the executor start its watchdog before time moves.
	time.Sleep(50 * time.Millisecond)
	startedAt := fake.Now()
	for elapsed := time.Duration(0); elapsed < quietFor; elapsed += 15 * time.Second {
		fake.Advance(15 * time.Second)
		time.Sleep(2 * time.Millisecond)
	}
	var stateWhileRunning jobs.State
	if afterAdvance != nil {
		if current, err := queue.Get(t.Context(), enqueued.ID); err == nil {
			stateWhileRunning = current.State
		}
		afterAdvance()
	}
	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		t.Fatal("the executor never returned")
	}
	job, err := queue.Get(t.Context(), enqueued.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stateWhileRunning != "" {
		job.State = stateWhileRunning
	}
	return job, fake, startedAt
}

func TestExecute_AJobThatShowsNoLifeForTheFloorIsCancelledAndStartedAgainAfterItsDelay(t *testing.T) {
	policy := jobs.StallPolicy{Floor: 10 * time.Minute, Restart: 5 * time.Minute}
	job, fake, _ := runHungJob(t, policy, func(ctx context.Context, _ jobs.Job) error {
		<-ctx.Done()
		return ctx.Err()
	}, 11*time.Minute, nil)

	if job.State == jobs.StateFailed || job.Attempts != 1 {
		t.Fatalf("state %q attempts %d, want it queued for another try", job.State, job.Attempts)
	}
	if want := fake.Now().Add(5 * time.Minute); job.RunAfter.Before(want.Add(-time.Minute)) || job.RunAfter.After(want.Add(time.Minute)) {
		t.Fatalf("RunAfter = %v, want about %v: the restart delay of its class", job.RunAfter, want)
	}
}

func TestExecute_AJobThatKeepsReportingProgressIsNeverCancelled(t *testing.T) {
	policy := jobs.StallPolicy{Floor: 5 * time.Minute, Restart: time.Minute}
	stop := make(chan struct{})
	job, _, _ := runHungJob(t, policy, func(ctx context.Context, job jobs.Job) error {
		for {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-stop:
				return nil
			case <-time.After(time.Millisecond):
				job.Progress.Add(1)
			}
		}
	}, 30*time.Minute, func() { close(stop) })
	if job.State != jobs.StateRunning {
		t.Fatalf("state %q, want the job still running: it kept reporting progress", job.State)
	}
}

type recordedRun struct {
	jobType    string
	start, end time.Time
}

type runLogSpy struct{ runs []recordedRun }

func (l *runLogSpy) RecordRun(jobType string, start, end time.Time) {
	l.runs = append(l.runs, recordedRun{jobType, start, end})
}

func TestExecute_EveryRunIsLoggedWithItsType(t *testing.T) {
	queue, fake := newQueue(t)
	spy := &runLogSpy{}
	executor := jobs.NewExecutor(queue, fake, jobs.ExecutorConfig{Owner: "worker-1", LeaseTTL: time.Minute, Logger: quietLogger(), RunLog: spy})
	executor.Handle(typeBackup, jobs.HandlerFunc(func(context.Context, jobs.Job) error {
		fake.Advance(3 * time.Second)
		return errors.New("fails after three seconds")
	}))
	mustEnqueue(t, queue, jobs.Request{Type: typeBackup})
	executor.Execute(t.Context(), claimOne(t, queue, jobs.PoolMaintenance, "worker-1"))

	if len(spy.runs) != 1 || spy.runs[0].jobType != string(typeBackup) || spy.runs[0].end.Sub(spy.runs[0].start) != 3*time.Second {
		t.Fatalf("runs = %+v, want one run of %s lasting 3s (failures count too)", spy.runs, typeBackup)
	}
}

// A worker that lost its lease queues no continuation: the job's new owner decides what happens next (SCHED-2).
func TestCompleteAndContinue_LostLeaseQueuesNothing(t *testing.T) {
	queue, _ := newQueue(t)
	mustEnqueue(t, queue, jobs.Request{Type: typeBackup})
	job := claimOne(t, queue, jobs.PoolMaintenance, "worker-1")
	attempt, err := queue.Start(t.Context(), job, "worker-1")
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := queue.CompleteAndContinue(t.Context(), job, "worker-2", attempt); !errors.Is(err, jobs.ErrLeaseLost) {
		t.Fatalf("CompleteAndContinue by another owner = %v, want ErrLeaseLost", err)
	}
	if claimable, err := queue.ClaimableIn(t.Context(), jobs.PoolMaintenance); err != nil || claimable != 0 {
		t.Errorf("claimable = %d (%v), want 0: no continuation without the lease", claimable, err)
	}
}

// A continuation that cannot be queued leaves the yielded job unfinished, so a failure cannot drop the rest of a sweep (SCHED-2).
func TestCompleteAndContinue_AFailedContinuationLeavesTheJobRunning(t *testing.T) {
	queue, _ := newQueue(t)
	mustEnqueue(t, queue, jobs.Request{Type: typeBackup})
	job := claimOne(t, queue, jobs.PoolMaintenance, "worker-1")
	attempt, err := queue.Start(t.Context(), job, "worker-1")
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	unqueueable := job
	unqueueable.Type = "no.such.type"
	if err := queue.CompleteAndContinue(t.Context(), unqueueable, "worker-1", attempt); !errors.Is(err, jobs.ErrUnknownType) {
		t.Fatalf("CompleteAndContinue = %v, want ErrUnknownType", err)
	}
	if after, err := queue.Get(t.Context(), job.ID); err != nil || after.State != jobs.StateRunning {
		t.Errorf("job = %+v, %v; want it still RUNNING", after, err)
	}
}

// A handler that ignores its cancel keeps the job's lease and action key: the worker is freed, the retry waits for the
// old attempt to return.
func TestExecute_AnAbandonedHandlerStillOwnsItsJobUntilItReturns(t *testing.T) {
	queue, fake := newQueue(t)
	running := jobs.NewRunning(fake)
	policy := jobs.StallPolicy{Floor: 10 * time.Minute, Restart: time.Minute}
	executor := jobs.NewExecutor(queue, fake, jobs.ExecutorConfig{
		Owner: "worker-1", LeaseTTL: 24 * time.Hour, Logger: quietLogger(), Running: running, Watchdog: fixedWatchdog(policy),
	})
	release := make(chan struct{})
	executor.Handle(typeBackup, jobs.HandlerFunc(func(context.Context, jobs.Job) error {
		<-release
		return nil
	}))
	enqueued := mustEnqueue(t, queue, jobs.Request{Type: typeBackup})
	claimed := claimOne(t, queue, jobs.PoolMaintenance, "worker-1")
	finished := make(chan struct{})
	go func() { executor.Execute(t.Context(), claimed); close(finished) }()
	time.Sleep(50 * time.Millisecond)
	for elapsed := time.Duration(0); elapsed < 12*time.Minute+45*time.Second; elapsed += 15 * time.Second {
		fake.Advance(15 * time.Second)
		time.Sleep(2 * time.Millisecond)
	}
	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		t.Fatal("the worker was not freed")
	}
	held, err := queue.Get(t.Context(), enqueued.ID)
	if err != nil || held.State != jobs.StateRunning {
		t.Fatalf("while the old attempt runs: state %q, %v; want the job still running", held.State, err)
	}
	if again, err := queue.ClaimableIn(t.Context(), jobs.PoolMaintenance); err != nil || again != 0 {
		t.Fatalf("claimable = %d, %v; want 0 while the old attempt is alive", again, err)
	}

	close(release)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if current, err := queue.Get(t.Context(), enqueued.ID); err == nil && current.State != jobs.StateRunning {
			if current.State == jobs.StateFailed || current.Attempts != 1 {
				t.Fatalf("state %q attempts %d, want it queued for another try", current.State, current.Attempts)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the failure was never recorded after the old attempt returned")
}

// A sweep that yields without advancing waits longer each time; one that advanced starts over at no wait.
func TestExecute_AYieldWithoutProgressWaitsLongerEachTime(t *testing.T) {
	queue, fake := newQueue(t)
	executor := jobs.NewExecutor(queue, fake, jobs.ExecutorConfig{
		Owner: "worker-1", LeaseTTL: time.Minute, Logger: quietLogger(), Running: jobs.NewRunning(fake),
	})
	advance := false
	executor.Handle(typeBackup, jobs.HandlerFunc(func(_ context.Context, job jobs.Job) error {
		if advance {
			job.Progress.Add(1)
		}
		return fmt.Errorf("sweep: %w", jobs.ErrYield)
	}))
	mustEnqueue(t, queue, jobs.Request{Type: typeBackup, ActionKey: "sweep"})

	// Runs the waiting job, then answers how many minutes pass before its continuation can be claimed.
	minutesUntilContinuation := func() int {
		executor.Execute(t.Context(), claimOne(t, queue, jobs.PoolMaintenance, "worker-1"))
		for minutes := 0; minutes < 200; minutes++ {
			claimable, err := queue.ClaimableIn(t.Context(), jobs.PoolMaintenance)
			if err != nil {
				t.Fatalf("ClaimableIn: %v", err)
			}
			if claimable == 1 {
				return minutes
			}
			fake.Advance(time.Minute)
		}
		return -1
	}
	var got []int
	for range 3 {
		got = append(got, minutesUntilContinuation())
	}
	advance = true
	got = append(got, minutesUntilContinuation())
	advance = false
	got = append(got, minutesUntilContinuation())
	if want := []int{1, 2, 4, 0, 1}; !slices.Equal(got, want) {
		t.Errorf("waits before the continuation = %v minutes, want %v", got, want)
	}
}

// An event-driven request with a gap does not start before the gap has passed since the type last finished.
func TestEnqueue_AMinGapKeepsAnEventDrivenJobAwayFromTheLastFinish(t *testing.T) {
	queue, fake := newQueue(t)
	executor := newExecutor(t, queue, fake, jobs.ModeNormal)
	executor.Handle(typeBackup, jobs.HandlerFunc(func(context.Context, jobs.Job) error { return nil }))
	mustEnqueue(t, queue, jobs.Request{Type: typeBackup})
	executor.Execute(t.Context(), claimOne(t, queue, jobs.PoolMaintenance, "worker-1"))

	eventDriven := mustEnqueue(t, queue, jobs.Request{Type: typeBackup, ActionKey: "event", MinGap: 30 * time.Minute})
	if want := fake.Now().Add(30 * time.Minute); !eventDriven.RunAfter.Equal(want) {
		t.Errorf("RunAfter = %s, want %s", eventDriven.RunAfter, want)
	}
	asked := mustEnqueue(t, queue, jobs.Request{Type: typeBackup, ActionKey: "asked"})
	if !asked.RunAfter.Equal(fake.Now()) {
		t.Errorf("a request without a gap waits until %s, want now", asked.RunAfter)
	}
}

// A request made while the same job runs is not lost when it says so: the job runs once more, whatever the outcome.
func TestEnqueue_ARepeatAskedForDuringTheRunFollowsIt(t *testing.T) {
	for name, outcome := range map[string]error{"succeeded": nil, "failed": jobs.Terminalf("test", "backup", errors.New("no"))} {
		for repeat, want := range map[bool]bool{true: true, false: false} {
			queue, fake := newQueue(t)
			executor := newExecutor(t, queue, fake, jobs.ModeNormal)
			request := jobs.Request{Type: typeBackup, ActionKey: "sweep", Repeat: repeat}
			executor.Handle(typeBackup, jobs.HandlerFunc(func(ctx context.Context, _ jobs.Job) error {
				for range 2 {
					if result, err := queue.Enqueue(ctx, request); err != nil || !result.Duplicate {
						t.Errorf("%s: asked during the run: %+v, %v", name, result, err)
					}
				}
				return outcome
			}))
			// Asked twice before it starts is still one run.
			mustEnqueue(t, queue, request)
			if _, err := queue.Enqueue(t.Context(), request); err != nil {
				t.Fatal(err)
			}
			executor.Execute(t.Context(), claimOne(t, queue, jobs.PoolMaintenance, "worker-1"))
			waiting, err := queue.HasActive(t.Context(), "sweep")
			if err != nil || waiting != want {
				t.Errorf("%s, repeat %v: another run waits: %v, %v", name, repeat, waiting, err)
			}
		}
	}
}

func TestExecute_AFailedJobWhoseSubjectIsGoneSucceeds(t *testing.T) {
	queue, fake := newQueue(t)
	executor := jobs.NewExecutor(queue, fake, jobs.ExecutorConfig{
		Owner: "worker-1", Mode: jobs.ModeNormal, LeaseTTL: time.Minute, Logger: quietLogger(),
		Gone: func(_ context.Context, job jobs.Job) bool { return job.ActionKey == "removed" },
	})
	executor.Handle(typeBackup, jobs.HandlerFunc(func(context.Context, jobs.Job) error {
		return errors.New("no rows in result set")
	}))
	for key, want := range map[string]bool{"removed": true, "present": false} {
		enqueued := mustEnqueue(t, queue, jobs.Request{Type: typeBackup, ActionKey: key})
		executor.Execute(t.Context(), claimOne(t, queue, jobs.PoolMaintenance, "worker-1"))
		finished, err := queue.Get(t.Context(), enqueued.ID)
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		if (finished.State == jobs.StateSucceeded) != want {
			t.Errorf("%s: State = %q, succeeded want %v", key, finished.State, want)
		}
	}
}
