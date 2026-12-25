package jobs

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"time"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/jobsdb"
)

// Outcome is how one attempt ended, recorded on job_attempt.
type Outcome string

// Attempt outcomes.
const (
	OutcomeSucceeded Outcome = "succeeded"
	// OutcomeYielded is a run that stopped with work left and queued its remainder.
	OutcomeYielded   Outcome = "yielded"
	OutcomeFailed    Outcome = "failed"
	OutcomeRetrying  Outcome = "retrying"
	OutcomeReclaimed Outcome = "reclaimed"
	// OutcomeInterrupted is a run the process shutdown cut short; it is not counted as an attempt.
	OutcomeInterrupted Outcome = "interrupted"
)

// Complete marks a job succeeded and closes its attempt.
func (q *Queue) Complete(ctx context.Context, job Job, owner string, attempt Attempt) error {
	now := q.clock.Now()

	var affected int64
	err := q.store.Write(ctx, store.PrioNormal, func(ctx context.Context, tx *sql.Tx) error {
		queries := q.queries.WithTx(tx)
		rows, err := queries.CompleteJob(ctx, jobsdb.CompleteJobParams{
			UpdatedAt: now.Unix(), ID: job.ID, LeaseOwner: nullString(owner),
		})
		if err != nil {
			return err
		}
		affected = rows
		if rows == 0 {
			return nil
		}
		return queries.RecordAttemptFinish(ctx, jobsdb.RecordAttemptFinishParams{
			FinishedAt: sql.NullInt64{Int64: now.Unix(), Valid: true},
			Outcome:    nullString(string(OutcomeSucceeded)),
			Error:      sql.NullString{},
			ID:         attempt.ID,
		})
	})
	if err != nil {
		return fmt.Errorf("jobs: complete %d: %w", job.ID, err)
	}
	if affected == 0 {
		return fmt.Errorf("%w: job %d", ErrLeaseLost, job.ID)
	}
	q.clearIdleYields(job)
	q.noteFinished(job.Type)
	return q.runRepeat(ctx, job)
}

// A job that yields without having advanced waits before its remainder runs, and longer each time it repeats, so a
// slice that makes no headway cannot occupy its pool all day.
const (
	idleYieldDelay    = time.Minute
	idleYieldMaxDelay = time.Hour
)

// idleYieldBackoff counts consecutive yields without progress per job key and answers the delay for this one; progress resets it.
func (q *Queue) idleYieldBackoff(job Job, advanced bool) time.Duration {
	key := cmp.Or(job.ActionKey, string(job.Type))
	q.idleMu.Lock()
	defer q.idleMu.Unlock()
	if advanced {
		delete(q.idleYields, key)
		return 0
	}
	if q.idleYields == nil {
		q.idleYields = map[string]int{}
	}
	repeats := q.idleYields[key]
	q.idleYields[key] = repeats + 1
	return min(idleYieldDelay<<min(repeats, 6), idleYieldMaxDelay)
}

// clearIdleYields forgets a job key's run of idle yields once it finishes for good.
func (q *Queue) clearIdleYields(job Job) {
	q.idleMu.Lock()
	defer q.idleMu.Unlock()
	delete(q.idleYields, cmp.Or(job.ActionKey, string(job.Type)))
}

// CompleteAndContinue marks a yielded job succeeded and queues its remainder in the same transaction, so a crash cannot drop the rest.
func (q *Queue) CompleteAndContinue(ctx context.Context, job Job, owner string, attempt Attempt) error {
	now := q.clock.Now()
	taskKey := TaskKeyFrom(ctx)
	var runAfter time.Time
	if delay := q.idleYieldBackoff(job, job.Progress.advanced()); delay > 0 {
		runAfter = now.Add(delay)
	}
	var affected int64
	err := q.store.Write(ctx, store.PrioNormal, func(ctx context.Context, tx *sql.Tx) error {
		queries := q.queries.WithTx(tx)
		rows, err := queries.CompleteJob(ctx, jobsdb.CompleteJobParams{UpdatedAt: now.Unix(), ID: job.ID, LeaseOwner: nullString(owner)})
		if err != nil {
			return err
		}
		affected = rows
		if rows == 0 {
			return nil
		}
		if err := queries.RecordAttemptFinish(ctx, jobsdb.RecordAttemptFinishParams{
			FinishedAt: sql.NullInt64{Int64: now.Unix(), Valid: true},
			Outcome:    nullString(string(OutcomeYielded)),
			ID:         attempt.ID,
		}); err != nil {
			return err
		}
		_, err = q.enqueueIn(ctx, queries, Request{
			Type: job.Type, ActionKey: job.ActionKey, Priority: job.Priority, Payload: job.Payload,
			CorrelationID: job.CorrelationID, UserID: job.UserID, CategoryID: job.CategoryID, RunAfter: runAfter,
		}, taskKey)
		return err
	})
	if err != nil {
		return fmt.Errorf("jobs: complete and continue %d: %w", job.ID, err)
	}
	if affected == 0 {
		return fmt.Errorf("%w: job %d", ErrLeaseLost, job.ID)
	}
	q.takeRepeat(job.ActionKey) // the continuation covers it
	q.Nudge()
	return nil
}

// Resolution is what Fail decided, so a caller can log it without re-deriving
// the classification.
type Resolution struct {
	Class Class
	// Retrying is false when the job has gone to FAILED.
	Retrying bool
	// RunAfter is when the retry is due; zero when not retrying.
	RunAfter time.Time
}

// Fail records a failed attempt and decides what happens next.
func (q *Queue) Fail(ctx context.Context, job Job, owner string, attempt Attempt, cause error) (Resolution, error) {
	class := Classify(cause)
	now := q.clock.Now()

	resolution := Resolution{Class: class}
	// job.Attempts is the count before this attempt; Start incremented the row.
	attemptsUsed := job.Attempts + 1
	var stalled interface{ RetryAfter() time.Duration }
	switch {
	case errors.As(cause, &stalled) && attemptsUsed < job.MaxAttempts+extraStallAttempts:
		resolution.Retrying = true
		resolution.RunAfter = now.Add(stalled.RetryAfter())
	case class == ClassRetryable && attemptsUsed < job.MaxAttempts:
		resolution.Retrying = true
		resolution.RunAfter = now.Add(q.jitter(backoffFor(attemptsUsed)))
	}

	message := ""
	if cause != nil {
		message = cause.Error()
	}

	var affected int64
	err := q.store.Write(ctx, store.PrioNormal, func(ctx context.Context, tx *sql.Tx) error {
		queries := q.queries.WithTx(tx)

		var rows int64
		var err error
		if resolution.Retrying {
			rows, err = queries.RetryJob(ctx, jobsdb.RetryJobParams{
				RunAfter:   resolution.RunAfter.Unix(),
				LastError:  nullString(message),
				UpdatedAt:  now.Unix(),
				ID:         job.ID,
				LeaseOwner: nullString(owner),
			})
		} else {
			rows, err = queries.FailJob(ctx, jobsdb.FailJobParams{
				LastError:  nullString(message),
				UpdatedAt:  now.Unix(),
				ID:         job.ID,
				LeaseOwner: nullString(owner),
			})
		}
		if err != nil {
			return err
		}
		affected = rows
		if rows == 0 {
			return nil
		}

		outcome := OutcomeFailed
		if resolution.Retrying {
			outcome = OutcomeRetrying
		}
		return queries.RecordAttemptFinish(ctx, jobsdb.RecordAttemptFinishParams{
			FinishedAt: sql.NullInt64{Int64: now.Unix(), Valid: true},
			Outcome:    nullString(string(outcome)),
			Error:      nullString(message),
			ID:         attempt.ID,
		})
	})
	if err != nil {
		return Resolution{}, fmt.Errorf("jobs: fail %d: %w", job.ID, err)
	}
	if affected == 0 {
		return Resolution{}, fmt.Errorf("%w: job %d", ErrLeaseLost, job.ID)
	}
	q.noteFinished(job.Type)
	if resolution.Retrying {
		q.Nudge()
		return resolution, nil
	}
	return resolution, q.runRepeat(ctx, job)
}

// Release puts a job whose run shutdown cut short back in the queue, its attempt given back.
func (q *Queue) Release(ctx context.Context, job Job, owner string, attempt Attempt) error {
	return q.release(ctx, job, owner, attempt, "interrupted by shutdown")
}

// ReleasePaused puts a job a pause interrupted back in the queue, its attempt given back; it waits there until resumed.
func (q *Queue) ReleasePaused(ctx context.Context, job Job, owner string, attempt Attempt) error {
	return q.release(ctx, job, owner, attempt, "paused")
}

func (q *Queue) release(ctx context.Context, job Job, owner string, attempt Attempt, reason string) error {
	now := q.clock.Now()
	var affected int64
	err := q.store.Write(ctx, store.PrioNormal, func(ctx context.Context, tx *sql.Tx) error {
		queries := q.queries.WithTx(tx)
		rows, err := queries.ReleaseInterruptedJob(ctx, jobsdb.ReleaseInterruptedJobParams{Now: now.Unix(), ID: job.ID, LeaseOwner: nullString(owner), Reason: nullString(reason)})
		if err != nil {
			return err
		}
		affected = rows
		if rows == 0 {
			return nil
		}
		return queries.RecordAttemptFinish(ctx, jobsdb.RecordAttemptFinishParams{
			FinishedAt: sql.NullInt64{Int64: now.Unix(), Valid: true},
			Outcome:    nullString(string(OutcomeInterrupted)),
			Error:      nullString(reason),
			ID:         attempt.ID,
		})
	})
	if err != nil {
		return fmt.Errorf("jobs: release %d: %w", job.ID, err)
	}
	if affected == 0 {
		return fmt.Errorf("%w: job %d", ErrLeaseLost, job.ID)
	}
	q.Nudge()
	return nil
}

// Cancel stops a job that has not finished. A job already running keeps running
// until its worker notices; the state change is what the worker sees.
func (q *Queue) Cancel(ctx context.Context, id int64) error {
	return q.CancelWithReason(ctx, id, "cancelled")
}

// CancelWithReason cancels and records why, so a job that vanished from the
// queue can still explain itself.
func (q *Queue) CancelWithReason(ctx context.Context, id int64, reason string) error {
	now := q.clock.Now()

	var affected int64
	err := q.store.Write(ctx, store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		rows, err := q.queries.WithTx(tx).CancelJob(ctx, jobsdb.CancelJobParams{
			Reason: nullString(reason),
			Now:    now.Unix(),
			ID:     id,
		})
		affected = rows
		return err
	})
	if err != nil {
		return fmt.Errorf("jobs: cancel %d: %w", id, err)
	}
	if affected == 0 {
		return fmt.Errorf("%w: job %d is not cancellable", ErrNotFound, id)
	}
	return nil
}

// MaxReclaims bounds reaped leases, so a job that kills its process every time still stops.
const MaxReclaims = 10

// Reclaimed describes one job the reaper took back.
type Reclaimed struct {
	ID          int64
	Type        Type
	Pool        Pool
	State       State
	Attempts    int
	MaxAttempts int
	Reclaims    int
}

// ReclaimExpired returns abandoned jobs to the queue, or fails one reaped MaxReclaims times.
func (q *Queue) ReclaimExpired(ctx context.Context) ([]Reclaimed, error) {
	now := q.clock.Now()
	reason := nullString("lease expired; the worker holding it stopped without reporting")

	var rows []jobsdb.ReclaimExpiredLeasesRow
	err := q.store.Write(ctx, store.PrioNormal, func(ctx context.Context, tx *sql.Tx) error {
		queries := q.queries.WithTx(tx)
		reclaimed, err := queries.ReclaimExpiredLeases(ctx, jobsdb.ReclaimExpiredLeasesParams{
			MaxReclaims: MaxReclaims, Reason: reason, Now: now.Unix(),
		})
		if err != nil || len(reclaimed) == 0 {
			return err
		}
		rows = reclaimed
		ids := make([]int64, 0, len(reclaimed))
		for _, row := range reclaimed {
			ids = append(ids, row.ID)
		}
		jobIDs, err := json.Marshal(ids)
		if err != nil {
			return err
		}
		return queries.CloseReclaimedAttempts(ctx, jobsdb.CloseReclaimedAttemptsParams{
			Now: sql.NullInt64{Int64: now.Unix(), Valid: true}, Reason: reason, JobIds: string(jobIDs),
		})
	})
	if err != nil {
		return nil, fmt.Errorf("jobs: reclaim expired leases: %w", err)
	}

	reclaimed := make([]Reclaimed, 0, len(rows))
	for _, row := range rows {
		reclaimed = append(reclaimed, Reclaimed{
			ID:          row.ID,
			Type:        Type(row.Type),
			Pool:        Pool(row.Pool),
			State:       State(row.State),
			Attempts:    int(row.Attempts),
			MaxAttempts: int(row.MaxAttempts),
			Reclaims:    int(row.Reclaims),
		})
	}
	return reclaimed, nil
}

// Attempts lists a job's recorded attempts, oldest first.
func (q *Queue) Attempts(ctx context.Context, jobID int64) ([]Attempt, error) {
	rows, err := q.queries.ListAttempts(ctx, jobID)
	if err != nil {
		return nil, fmt.Errorf("jobs: list attempts for %d: %w", jobID, err)
	}
	attempts := make([]Attempt, 0, len(rows))
	for _, row := range rows {
		attempts = append(attempts, convertAttempt(row))
	}
	return attempts, nil
}

// Counts reports how many jobs sit in each state, per pool, for the dashboard
// and the mnx_job_queue_depth metric.
func (q *Queue) Counts(ctx context.Context) (map[State]map[Pool]int64, error) {
	rows, err := q.queries.CountJobsByState(ctx)
	if err != nil {
		return nil, fmt.Errorf("jobs: count by state: %w", err)
	}
	counts := make(map[State]map[Pool]int64)
	for _, row := range rows {
		state := State(row.State)
		if counts[state] == nil {
			counts[state] = make(map[Pool]int64)
		}
		counts[state][Pool(row.Pool)] = row.Total
	}
	return counts, nil
}

// fullJitter spreads a backoff over [0, d].
func fullJitter(d time.Duration) time.Duration {
	if d <= 0 {
		return 0
	}
	return time.Duration(rand.Int64N(int64(d)) + 1)
}

// NoJitter returns a backoff unchanged, for tests and deterministic mode.
func NoJitter(d time.Duration) time.Duration { return d }

// CancelWaitingForCategory cancels the jobs not yet started whose payload names the library, and answers how many; a
// merged-away library has nothing left for them to do.
func (q *Queue) CancelWaitingForCategory(ctx context.Context, categoryID int64, reason string) (int64, error) {
	var cancelled int64
	err := q.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		rows, err := q.queries.WithTx(tx).CancelWaitingJobsOfCategory(ctx, jobsdb.CancelWaitingJobsOfCategoryParams{
			Reason: nullString(reason), Now: q.clock.Now().Unix(), CategoryID: categoryID,
		})
		cancelled = rows
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("jobs: cancel the waiting jobs of library %d: %w", categoryID, err)
	}
	return cancelled, nil
}
