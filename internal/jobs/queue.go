package jobs

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/jobsdb"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/paginate"
)

var (
	// ErrUnknownType reports a job type that was never registered.
	ErrUnknownType = errors.New("jobs: unknown type")

	// ErrNotFound reports a job id that is not in the queue.
	ErrNotFound = errors.New("jobs: not found")

	// ErrLeaseLost reports an operation by a worker that no longer holds the lease, because the
	// reaper took it back.
	ErrLeaseLost = errors.New("jobs: lease no longer held")
)

// DefaultLeaseTTL is how long a claim lasts without renewal (section 7.2).
const DefaultLeaseTTL = 60 * time.Second

// Queue is the durable job queue over jobs.db.
type Queue struct {
	store    *store.Store
	queries  *jobsdb.Queries
	clock    clock.Clock
	registry *Registry
	// jitter spreads backoff. Injected so retry timing is deterministic in
	// tests (ADR-17).
	jitter func(time.Duration) time.Duration
	// wake tells the dispatcher that work may be claimable now, so it need not poll for it with writes (SCHED-1).
	wake chan struct{}
	// owners names the task each job type belongs to, for jobs no task started (a scan queueing a probe).
	ownersMu sync.Mutex
	owners   map[Type]string
	// idleYields counts, per job key, the yields in a row that made no progress.
	idleMu     sync.Mutex
	idleYields map[string]int
	// finishedAt is when a job of each type last ended in this process, for Request.MinGap.
	finishedMu sync.Mutex
	finishedAt map[Type]time.Time
	// repeats holds, per action key, a Request.Repeat made while that job ran. Memory is enough: a job a restart cuts
	// short runs again as a whole.
	repeatsMu sync.Mutex
	repeats   map[string]Request
}

func (q *Queue) keepRepeat(request Request) {
	q.repeatsMu.Lock()
	defer q.repeatsMu.Unlock()
	if q.repeats == nil {
		q.repeats = map[string]Request{}
	}
	q.repeats[request.ActionKey] = request
}

// takeRepeat answers and forgets the request kept for an action key.
func (q *Queue) takeRepeat(actionKey string) (Request, bool) {
	q.repeatsMu.Lock()
	defer q.repeatsMu.Unlock()
	request, kept := q.repeats[actionKey]
	delete(q.repeats, actionKey)
	return request, kept
}

// runRepeat queues the request made while the job that just ended was running.
func (q *Queue) runRepeat(ctx context.Context, ended Job) error {
	request, kept := q.takeRepeat(ended.ActionKey)
	if !kept {
		return nil
	}
	_, err := q.Enqueue(ctx, request)
	return err
}

func (q *Queue) noteFinished(jobType Type) {
	q.finishedMu.Lock()
	defer q.finishedMu.Unlock()
	if q.finishedAt == nil {
		q.finishedAt = map[Type]time.Time{}
	}
	q.finishedAt[jobType] = q.clock.Now()
}

// afterGap moves runAfter out to the end of the gap an event-driven request asked for.
func (q *Queue) afterGap(request Request, runAfter time.Time) time.Time {
	if request.MinGap <= 0 {
		return runAfter
	}
	q.finishedMu.Lock()
	defer q.finishedMu.Unlock()
	if last, ended := q.finishedAt[request.Type]; ended && last.Add(request.MinGap).After(runAfter) {
		return last.Add(request.MinGap)
	}
	return runAfter
}

// OwnType makes taskKey the owner of every job of jobType that no task enqueued, so pausing the task holds them too.
func (q *Queue) OwnType(jobType Type, taskKey string) {
	q.ownersMu.Lock()
	defer q.ownersMu.Unlock()
	if q.owners == nil {
		q.owners = map[Type]string{}
	}
	q.owners[jobType] = taskKey
}

func (q *Queue) ownerOf(jobType Type) string {
	q.ownersMu.Lock()
	defer q.ownersMu.Unlock()
	return q.owners[jobType]
}

// NewQueue builds a queue. A nil jitter takes full jitter.
func NewQueue(jobStore *store.Store, cl clock.Clock, registry *Registry,
	jitter func(time.Duration) time.Duration) *Queue {
	if jitter == nil {
		jitter = fullJitter
	}
	return &Queue{
		store:    jobStore,
		queries:  jobsdb.New(jobStore.Read()),
		clock:    cl,
		registry: registry,
		jitter:   jitter,
		wake:     make(chan struct{}, 1),
	}
}

// Wake yields once after something may have become claimable; signals that arrive together collapse into one.
func (q *Queue) Wake() <-chan struct{} { return q.wake }

// Nudge asks the dispatcher to look for work now.
func (q *Queue) Nudge() {
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

// EnqueueResult reports what happened (ADR-6).
type EnqueueResult struct {
	Job       Job
	Duplicate bool
}

// Enqueue adds a job, or returns the active one already carrying its action key (ADR-3).
func (q *Queue) Enqueue(ctx context.Context, request Request) (EnqueueResult, error) {
	var result EnqueueResult
	taskKey := TaskKeyFrom(ctx)
	err := q.store.Write(ctx, store.PrioNormal, func(ctx context.Context, tx *sql.Tx) error {
		var err error
		result, err = q.enqueueIn(ctx, q.queries.WithTx(tx), request, taskKey)
		return err
	})
	if err != nil {
		return EnqueueResult{}, fmt.Errorf("jobs: enqueue %s: %w", request.Type, err)
	}
	q.Nudge()
	return result, nil
}

// enqueueIn is Enqueue inside a transaction the caller owns.
func (q *Queue) enqueueIn(ctx context.Context, queries *jobsdb.Queries, request Request, taskKey string) (EnqueueResult, error) {
	definition, known := q.registry.Lookup(request.Type)
	if !known {
		return EnqueueResult{}, fmt.Errorf("%w: %s", ErrUnknownType, request.Type)
	}
	taskKey = cmp.Or(taskKey, q.ownerOf(request.Type))

	now := q.clock.Now()
	runAfter := request.RunAfter
	if runAfter.IsZero() {
		runAfter = now
	}
	if !askedByHand(ctx) {
		runAfter = q.afterGap(request, runAfter)
	}
	priority := request.Priority
	if priority == 0 {
		priority = PriorityNormal
	}

	if request.ActionKey != "" {
		existing, err := queries.FindActiveJobByActionKey(ctx, sql.NullString{
			String: request.ActionKey, Valid: true,
		})
		if err == nil {
			// A caller asking more urgently moves it up; only a person's request ends a retry's or a gap's wait early.
			due := existing.RunAfter
			if askedByHand(ctx) {
				due = min(due, now.Unix())
			}
			if err := queries.HurryWaitingJob(ctx, jobsdb.HurryWaitingJobParams{
				Priority: int64(priority), RunAfter: due, Now: now.Unix(), ID: existing.ID,
			}); err != nil {
				return EnqueueResult{}, fmt.Errorf("move up: %w", err)
			}
			if State(existing.State) == StatePending || State(existing.State) == StatePendingRetry {
				existing.Priority, existing.RunAfter = max(existing.Priority, int64(priority)), due
			}
			if request.Repeat && State(existing.State) == StateRunning {
				q.keepRepeat(request)
			}
			return EnqueueResult{Job: convertJob(existing), Duplicate: true}, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return EnqueueResult{}, fmt.Errorf("look up action key: %w", err)
		}
	}

	created, err := queries.EnqueueJob(ctx, jobsdb.EnqueueJobParams{
		Type:          string(request.Type),
		Pool:          string(definition.Pool),
		ActionKey:     nullString(request.ActionKey),
		Priority:      int64(priority),
		PayloadJson:   string(request.Payload),
		State:         string(StatePending),
		Mutating:      boolToInt(definition.Mutating),
		MaxAttempts:   int64(definition.MaxAttempts),
		RunAfter:      runAfter.Unix(),
		CorrelationID: nullString(request.CorrelationID),
		UserID:        nullInt(request.UserID),
		CreatedAt:     now.Unix(),
		UpdatedAt:     now.Unix(),
		CategoryID:    nullInt(request.CategoryID),
	})
	if err != nil {
		return EnqueueResult{}, fmt.Errorf("insert: %w", err)
	}
	if taskKey != "" {
		if err := queries.RecordJobTask(ctx, jobsdb.RecordJobTaskParams{JobID: created.ID, TaskKey: taskKey}); err != nil {
			return EnqueueResult{}, fmt.Errorf("record task: %w", err)
		}
	}
	return EnqueueResult{Job: convertJob(created)}, nil
}

// HasActive reports whether a job with this action key is waiting or running.
func (q *Queue) HasActive(ctx context.Context, actionKey string) (bool, error) {
	_, err := q.queries.FindActiveJobByActionKey(ctx, sql.NullString{String: actionKey, Valid: true})
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("jobs: look up action key: %w", err)
	}
	return true, nil
}

// Get reads one job.
func (q *Queue) Get(ctx context.Context, id int64) (Job, error) {
	row, err := q.queries.GetJob(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return Job{}, fmt.Errorf("%w: job %d", ErrNotFound, id)
	}
	if err != nil {
		return Job{}, fmt.Errorf("jobs: get %d: %w", id, err)
	}
	return convertJob(row), nil
}

// Claim leases up to capacity jobs for one pool.
func (q *Queue) Claim(ctx context.Context, pool Pool, owner string, capacity int,
	leaseTTL time.Duration) ([]Job, error) {
	if capacity <= 0 {
		return nil, nil
	}
	if leaseTTL <= 0 {
		leaseTTL = DefaultLeaseTTL
	}

	now := q.clock.Now()
	var claimed []jobsdb.Job
	err := q.store.Write(ctx, store.PrioNormal, func(ctx context.Context, tx *sql.Tx) error {
		rows, err := q.queries.WithTx(tx).ClaimJobs(ctx, jobsdb.ClaimJobsParams{
			LeaseOwner:     nullString(owner),
			LeaseExpiresAt: sql.NullInt64{Int64: now.Add(leaseTTL).Unix(), Valid: true},
			Now:            now.Unix(),
			TargetPool:     string(pool),
			Capacity:       int64(capacity),
		})
		claimed = rows
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("jobs: claim for %s: %w", pool, err)
	}

	jobs := make([]Job, 0, len(claimed))
	for _, row := range claimed {
		jobs = append(jobs, convertJob(row))
	}

	// The subquery's ORDER BY decides which jobs are claimed, not the order
	// RETURNING yields them in, which SQLite leaves unspecified.
	sort.SliceStable(jobs, func(i, j int) bool {
		if jobs[i].Priority != jobs[j].Priority {
			return jobs[i].Priority > jobs[j].Priority
		}
		return jobs[i].RunAfter.Before(jobs[j].RunAfter)
	})
	return jobs, nil
}

// ClaimableIn is how many jobs of a pool could be started now.
func (q *Queue) ClaimableIn(ctx context.Context, pool Pool) (int64, error) {
	total, err := q.queries.CountClaimableInPool(ctx, jobsdb.CountClaimableInPoolParams{TargetPool: string(pool), Now: q.clock.Now().Unix()})
	if err != nil {
		return 0, fmt.Errorf("jobs: count claimable in %s: %w", pool, err)
	}
	return total, nil
}

// Start moves a claimed job to running and records the attempt.
func (q *Queue) Start(ctx context.Context, job Job, owner string) (Attempt, error) {
	now := q.clock.Now()
	var attempt jobsdb.JobAttempt

	err := q.store.Write(ctx, store.PrioNormal, func(ctx context.Context, tx *sql.Tx) error {
		queries := q.queries.WithTx(tx)
		started, err := queries.StartJob(ctx, jobsdb.StartJobParams{
			UpdatedAt:  now.Unix(),
			ID:         job.ID,
			LeaseOwner: nullString(owner),
		})
		if err != nil {
			return err
		}
		// Reaped between claim and start: another worker may hold it now, so this one must not run it.
		if started == 0 {
			return ErrLeaseLost
		}
		recorded, err := queries.RecordAttemptStart(ctx, jobsdb.RecordAttemptStartParams{
			JobID:      job.ID,
			Attempt:    int64(job.Attempts + 1),
			LeaseOwner: owner,
			StartedAt:  now.Unix(),
		})
		attempt = recorded
		return err
	})
	if err != nil {
		return Attempt{}, fmt.Errorf("jobs: start %d: %w", job.ID, err)
	}
	return convertAttempt(attempt), nil
}

// Renew extends a lease.
func (q *Queue) Renew(ctx context.Context, job Job, owner string, leaseTTL time.Duration) error {
	if leaseTTL <= 0 {
		leaseTTL = DefaultLeaseTTL
	}
	now := q.clock.Now()

	var affected int64
	err := q.store.Write(ctx, store.PrioNormal, func(ctx context.Context, tx *sql.Tx) error {
		rows, err := q.queries.WithTx(tx).RenewLease(ctx, jobsdb.RenewLeaseParams{
			LeaseExpiresAt: sql.NullInt64{Int64: now.Add(leaseTTL).Unix(), Valid: true},
			UpdatedAt:      now.Unix(),
			ID:             job.ID,
			LeaseOwner:     nullString(owner),
		})
		affected = rows
		return err
	})
	if err != nil {
		return fmt.Errorf("jobs: renew %d: %w", job.ID, err)
	}
	if affected == 0 {
		return fmt.Errorf("%w: job %d", ErrLeaseLost, job.ID)
	}
	return nil
}

// PruneFinished deletes up to batchSize jobs that finished before before, with their attempts; how many went.
func (q *Queue) PruneFinished(ctx context.Context, before time.Time, batchSize int) (int64, error) {
	var deleted int64
	err := q.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		var err error
		deleted, err = q.queries.WithTx(tx).DeleteFinishedJobsBefore(ctx, jobsdb.DeleteFinishedJobsBeforeParams{
			Before: before.Unix(), BatchSize: int64(batchSize),
		})
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("jobs: prune finished: %w", err)
	}
	return deleted, nil
}

// Visibility narrows a job listing to what a caller may see (ADR-27, Invariant 36).
type Visibility struct {
	// Categories the caller may read. A job scoped to any other category is
	// invisible.
	Categories []int64
	// System admits jobs belonging to no category -- backups, database maintenance.
	System bool
}

// ListPage returns one page of jobs the caller may see, newest first (Invariant 32).
func (q *Queue) ListPage(ctx context.Context, visibility Visibility, state State,
	after paginate.Cursor, limit int) (paginate.Page[Job], error) {
	limit = paginate.ClampLimit(limit)

	categories, err := json.Marshal(visibility.Categories)
	if err != nil {
		return paginate.Page[Job]{}, fmt.Errorf("jobs: encode visible categories: %w", err)
	}

	afterSort, afterID := after.Bounds(true)
	// One more row than asked for, so the last page is recognisable without a
	// second counting query.
	var rows []jobsdb.Job
	if state == "" {
		rows, err = q.queries.ListJobsPage(ctx, jobsdb.ListJobsPageParams{
			IncludeSystem:     boolToInt(visibility.System),
			VisibleCategories: string(categories),
			AfterSort:         afterSort,
			AfterID:           afterID,
			PageSize:          int64(limit + 1),
		})
	} else {
		rows, err = q.queries.ListJobsPageInState(ctx, jobsdb.ListJobsPageInStateParams{
			State:             string(state),
			IncludeSystem:     boolToInt(visibility.System),
			VisibleCategories: string(categories),
			AfterSort:         afterSort,
			AfterID:           afterID,
			PageSize:          int64(limit + 1),
		})
	}
	if err != nil {
		return paginate.Page[Job]{}, fmt.Errorf("jobs: list page: %w", err)
	}

	jobs := make([]Job, 0, len(rows))
	for _, row := range rows {
		jobs = append(jobs, convertJob(row))
	}
	return paginate.Build(jobs, limit, func(job Job) paginate.Cursor {
		return paginate.Cursor{Sort: job.UpdatedAt.Unix(), ID: job.ID}
	}), nil
}
