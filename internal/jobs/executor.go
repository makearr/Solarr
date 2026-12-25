package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sync"
	"time"

	"github.com/makearr/Solarr/internal/nodes"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/iogate"
	"github.com/makearr/Solarr/internal/platform/logbuffer"
	"github.com/makearr/Solarr/internal/platform/origin"
)

// Mode is the dry-run level (ADR-20).
type Mode string

// The dry-run modes.
const (
	// ModeNormal acts on decisions.
	ModeNormal Mode = "normal"
	// ModeObserve scans and reports what it would do, contacting nothing.
	ModeObserve Mode = "observe"
	// ModeShadow adds indexer polling and full scoring, still writing nothing.
	ModeShadow Mode = "shadow"
)

// AllowsMutation reports whether jobs that change something may run.
func (m Mode) AllowsMutation() bool { return m == ModeNormal || m == "" }

// Handler runs one job. Returning a classified *Error decides what happens
// next; anything else is classified by Classify.
type Handler interface {
	Run(ctx context.Context, job Job) error
}

// HandlerFunc adapts a function to Handler.
type HandlerFunc func(ctx context.Context, job Job) error

// Run satisfies Handler.
func (f HandlerFunc) Run(ctx context.Context, job Job) error { return f(ctx, job) }

// ErrNoHandler reports a job whose type has no handler registered. It is a
// wiring mistake, so it fails fatally rather than retrying five times.
var ErrNoHandler = errors.New("jobs: no handler registered")

// ErrYield is a handler stopping early with work left, so a one-slot pool is shared: the job
// succeeds and an identical continuation queues behind whatever was already waiting.
var ErrYield = errors.New("jobs: yielded with work left")

// Executor runs claimed jobs (ADR-20, Invariant 31).
type Executor struct {
	queue    *Queue
	clock    clock.Clock
	logger   *slog.Logger
	owner    string
	mode     Mode
	leaseTTL time.Duration
	running  *Running
	diskGate DiskGate
	watchdog Watchdog
	runLog   RunLog
	pauses   *Pauses
	gone     func(context.Context, Job) bool

	mu       sync.RWMutex
	handlers map[Type]Handler
}

// ExecutorConfig wires an executor.
type ExecutorConfig struct {
	// Owner identifies this process in a lease. A restart must not reuse the
	// previous value, or the reaper cannot tell a stale lease from a live one.
	Owner    string
	Mode     Mode
	LeaseTTL time.Duration
	Logger   *slog.Logger
	// Running is optional: told of every job while it runs, with its progress.
	Running *Running
	// DiskGate is optional: a job that uses a disk waits here for its turn on that disk.
	DiskGate DiskGate
	// Watchdog is optional: it names the jobs to cancel and start again when they hang.
	Watchdog Watchdog
	// RunLog is optional: told how long every job ran, for the scheduler's history.
	RunLog RunLog
	// Pauses is optional: a job of a paused task is put back in the queue, and a pause interrupts a running one.
	Pauses *Pauses
	// Gone is optional: a failed job whose subject was removed meanwhile is done, not failed.
	Gone func(context.Context, Job) bool
}

// RunLog keeps a record of when each kind of job ran and for how long.
type RunLog interface {
	RecordRun(jobType string, start, end time.Time)
}

// NewExecutor builds an executor.
func NewExecutor(queue *Queue, cl clock.Clock, config ExecutorConfig) *Executor {
	if config.LeaseTTL <= 0 {
		config.LeaseTTL = DefaultLeaseTTL
	}
	if config.Logger == nil {
		config.Logger = slog.Default()
	}
	if config.Mode == "" {
		config.Mode = ModeNormal
	}
	return &Executor{
		queue:    queue,
		clock:    cl,
		logger:   config.Logger.With(slog.String("owner", config.Owner)),
		owner:    config.Owner,
		mode:     config.Mode,
		leaseTTL: config.LeaseTTL,
		running:  config.Running,
		diskGate: config.DiskGate,
		watchdog: config.Watchdog,
		runLog:   config.RunLog,
		pauses:   config.Pauses,
		gone:     config.Gone,
		handlers: make(map[Type]Handler),
	}
}

// Handle registers the handler for a job type.
func (e *Executor) Handle(jobType Type, handler Handler) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.handlers[jobType] = handler
}

// Owner reports this executor's lease identity.
func (e *Executor) Owner() string { return e.owner }

// LeaseTTL reports how long this executor's leases last.
func (e *Executor) LeaseTTL() time.Duration { return e.leaseTTL }

// Execute runs one claimed job to completion and records the outcome.
func (e *Executor) Execute(ctx context.Context, job Job) {
	logger := e.logger.With(slog.Int64("job_id", job.ID), slog.String("type", string(job.Type)))

	// The gate, before anything is started or an attempt recorded: in a dry-run
	// mode a mutating job must leave no trace of having run.
	if job.Mutating && !e.mode.AllowsMutation() {
		e.refuse(ctx, job, logger)
		return
	}

	handler, found := e.handler(job.Type)
	if !found {
		e.failWithoutHandler(ctx, job, logger)
		return
	}

	attempt, err := e.queue.Start(ctx, job, e.owner)
	if err != nil {
		// Losing the lease between claim and start is normal under a slow
		// process: the reaper took the job back and someone else will run it.
		logger.Warn("could not start job", slog.Any("error", err))
		return
	}

	taskKey := e.pauses.taskOf(ctx, job.ID)
	running, cancelRun := context.WithCancelCause(ctx)
	stopRenewing := func() { cancelRun(nil) }
	renewalDone := e.renewUntilDone(running, func() { cancelRun(ErrLeaseLost) }, job, logger)
	untrack := e.pauses.track(job.ID, taskKey, cancelRun)
	// Checked after tracking, so a pause between the claim and here is not missed.
	if e.pauses.IsPaused(taskKey) {
		cancelRun(ErrPaused)
	}

	job.Progress = e.running.Start(job)
	ranFrom := e.clock.Now()
	var runErr error
	if cause := context.Cause(running); errors.Is(cause, ErrPaused) {
		runErr = cause
	} else {
		runErr = e.runWatched(logbuffer.With(WithTaskKey(running, taskKey), slog.Int64("job_id", job.ID)), handler, job)
	}
	e.running.Finish(job.ID)
	if e.runLog != nil && ctx.Err() == nil {
		e.runLog.RecordRun(string(job.Type), ranFrom, e.clock.Now())
	}

	settle := func(runErr error) {
		paused := errors.Is(context.Cause(running), ErrPaused)
		untrack()
		stopRenewing()
		<-renewalDone
		e.record(ctx, job, attempt, taskKey, runErr, paused, logger)
	}
	var abandoned *abandonedRun
	if errors.As(runErr, &abandoned) {
		// The worker is free again, the job is not: its lease keeps renewing and its outcome is recorded only once the
		// old attempt has returned, so a retry never overlaps it.
		go func() {
			<-abandoned.finished
			settle(abandoned.stalled)
		}()
		return
	}
	settle(runErr)
}

// record writes the outcome of one attempt to the queue.
func (e *Executor) record(ctx context.Context, job Job, attempt Attempt, taskKey string, runErr error, paused bool, logger *slog.Logger) {
	shutdown := ctx.Err() != nil && errors.Is(runErr, context.Canceled)
	// Recorded without cancellation: at shutdown the parent context ends too, and an unrecorded outcome waits out the lease.
	ctx = context.WithoutCancel(ctx)
	if runErr == nil {
		if err := e.queue.Complete(ctx, job, e.owner, attempt); err != nil {
			logger.Warn("could not record success", slog.Any("error", err))
		}
		return
	}
	if errors.Is(runErr, ErrYield) {
		// Its action key is free again once it succeeded, so the rest is queued under the same key.
		if err := e.queue.CompleteAndContinue(WithTaskKey(ctx, taskKey), job, e.owner, attempt); err != nil {
			logger.Warn("could not record a yield", slog.Any("error", err))
		}
		return
	}

	if paused {
		if err := e.queue.ReleasePaused(ctx, job, e.owner, attempt); err != nil {
			logger.Warn("could not put a paused job back", slog.Any("error", err))
		}
		return
	}

	if shutdown {
		if err := e.queue.Release(ctx, job, e.owner, attempt); err != nil {
			logger.Warn("could not release an interrupted job", slog.Any("error", err))
		}
		return
	}

	if e.gone != nil && e.gone(ctx, job) {
		logger.Debug("job subject was removed", slog.Any("error", runErr))
		if err := e.queue.Complete(ctx, job, e.owner, attempt); err != nil {
			logger.Warn("could not record success", slog.Any("error", err))
		}
		return
	}

	resolution, err := e.queue.Fail(ctx, job, e.owner, attempt, runErr)
	if err != nil {
		logger.Warn("could not record failure", slog.Any("error", err))
		return
	}
	logger.Log(ctx, levelFor(resolution.Class), "job failed",
		slog.String("class", string(resolution.Class)),
		slog.Bool("retrying", resolution.Retrying),
		slog.Any("error", runErr))
}

// runWatched runs the job in its turn on its disk; a job the watchdog names that shows no sign of life for too long is
// cancelled and fails with a StalledError, which the queue retries after the job's own restart delay.
func (e *Executor) runWatched(ctx context.Context, handler Handler, job Job) error {
	policy, watched := StallPolicy{}, false
	if e.watchdog != nil {
		policy, watched = e.watchdog.StallPolicy(job)
	}
	if !watched {
		return e.runOnDisk(ctx, handler, job)
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	finished := make(chan struct{})
	go func() { done <- e.runOnDisk(runCtx, handler, job); close(finished) }()

	ticker := e.clock.NewTicker(watchEvery)
	defer ticker.Stop()
	var stalled *StalledError
	var stalledAt time.Time
	for {
		select {
		case err := <-done:
			if stalled != nil && (err == nil || errors.Is(err, context.Canceled)) {
				return stalled
			}
			return err
		case <-ticker.C():
			now := e.clock.Now()
			if stalled != nil {
				if now.Sub(stalledAt) >= abandonGrace {
					e.logger.Warn("a hung job did not stop when cancelled; no longer waiting for it",
						slog.Int64("job_id", job.ID), slog.String("type", string(job.Type)))
					return &abandonedRun{stalled: stalled, finished: finished}
				}
				continue
			}
			if idle := e.hungFor(job, policy, now); idle > 0 {
				stalled = &StalledError{Type: job.Type, Idle: idle, RestartAfter: policy.Restart}
				stalledAt = now
				e.logger.Warn("job made no progress and is being cancelled",
					slog.Int64("job_id", job.ID), slog.String("type", string(job.Type)),
					slog.Duration("idle", idle), slog.Duration("restart_after", policy.Restart))
				cancel()
			}
		}
	}
}

// abandonedRun is what runWatched returns for a hung handler that ignored its cancel: the executor stops waiting for it,
// but finished closes only when it has really returned.
type abandonedRun struct {
	stalled  *StalledError
	finished <-chan struct{}
}

func (a *abandonedRun) Error() string { return a.stalled.Error() }

// hungFor is how long the job has been quiet when that is too long, else 0.
func (e *Executor) hungFor(job Job, policy StallPolicy, now time.Time) time.Duration {
	progress := e.running.progressOf(job.ID)
	if progress == nil {
		return 0
	}
	idle, waiting, perUnit := progress.quiet(now)
	if waiting {
		return 0
	}
	if idle > max(policy.Floor, stallFactor*perUnit) {
		return idle
	}
	return 0
}

// runOnDisk waits for the job's turn on its disk, when it has one, then runs it; the lease is renewed meanwhile.
func (e *Executor) runOnDisk(ctx context.Context, handler Handler, job Job) error {
	// Waiting for a worker node is not hanging either.
	if progress := e.running.progressOf(job.ID); progress != nil {
		ctx = nodes.WithWatch(ctx, progress)
	}
	if e.diskGate == nil {
		return runWithRecovery(ctx, handler, job)
	}
	turns := e.diskGate.TurnsFor(job)
	if progress := e.running.progressOf(job.ID); progress != nil {
		turns = beatingTurns{inner: turns, progress: progress}
	}
	ctx = iogate.WithTurns(ctx, turns)
	return runWithRecovery(ctx, handler, job)
}

// refuse cancels a mutating job in a dry-run mode (ADR-20).
func (e *Executor) refuse(ctx context.Context, job Job, logger *slog.Logger) {
	logger.Info("refusing a mutating job", slog.String("mode", string(e.mode)))
	if err := e.queue.CancelWithReason(ctx, job.ID,
		fmt.Sprintf("refused: %s is mutating and the mode is %s", job.Type, e.mode)); err != nil {
		logger.Warn("could not record the refusal", slog.Any("error", err))
	}
}

func (e *Executor) failWithoutHandler(ctx context.Context, job Job, logger *slog.Logger) {
	cause := Fatalf("jobs.execute", string(job.Type), ErrNoHandler)
	attempt, err := e.queue.Start(ctx, job, e.owner)
	if err != nil {
		logger.Warn("could not start job", slog.Any("error", err))
		return
	}
	if _, err := e.queue.Fail(ctx, job, e.owner, attempt, cause); err != nil {
		logger.Warn("could not record failure", slog.Any("error", err))
	}
	logger.Error("no handler for job type", slog.Any("error", cause))
}

func (e *Executor) handler(jobType Type) (Handler, bool) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	handler, found := e.handlers[jobType]
	return handler, found
}

// renewUntilDone keeps the lease alive while the handler runs, and cancels the handler if the
// lease is lost.
func (e *Executor) renewUntilDone(ctx context.Context, cancel context.CancelFunc,
	job Job, logger *slog.Logger) <-chan struct{} {
	done := make(chan struct{})

	// A third of the TTL, so two consecutive renewals can be missed before the
	// lease actually expires.
	interval := e.leaseTTL / 3
	if interval <= 0 {
		close(done)
		return done
	}

	go func() {
		defer close(done)
		ticker := e.clock.NewTicker(interval)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C():
				if err := e.queue.Renew(ctx, job, e.owner, e.leaseTTL); err != nil {
					if errors.Is(err, ErrLeaseLost) {
						logger.Warn("lease lost; stopping work on this job")
						cancel()
						return
					}
					logger.Warn("could not renew lease", slog.Any("error", err))
				}
			}
		}
	}()
	return done
}

// runWithRecovery turns a panicking handler into a failed job rather than a dead process
// (Invariant 26).
func runWithRecovery(ctx context.Context, handler Handler, job Job) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = Fatalf("jobs.execute", string(job.Type),
				fmt.Errorf("panic: %v\n%s", recovered, debug.Stack()))
		}
	}()
	return handler.Run(origin.With(ctx, "job "+string(job.Type)), job)
}

func levelFor(class Class) slog.Level {
	switch class {
	case ClassFatal:
		return slog.LevelError
	case ClassTerminal:
		return slog.LevelWarn
	default:
		return slog.LevelInfo
	}
}
