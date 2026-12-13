-- name: EnqueueJob :one
INSERT INTO job (
  type, pool, action_key, priority, payload_json, state, mutating,
  max_attempts, run_after, correlation_id, user_id,
  created_at, updated_at, category_id
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
RETURNING id, type, pool, action_key, priority, payload_json, state, mutating,
          attempts, max_attempts, run_after, lease_owner, lease_expires_at,
          depends_on, correlation_id, user_id, last_error, created_at, updated_at, category_id, reclaims;

-- name: GetJob :one
SELECT id, type, pool, action_key, priority, payload_json, state, mutating,
       attempts, max_attempts, run_after, lease_owner, lease_expires_at,
       depends_on, correlation_id, user_id, last_error, created_at, updated_at, category_id, reclaims
FROM job WHERE id = ?;

-- name: FindActiveJobByActionKey :one
SELECT id, type, pool, action_key, priority, payload_json, state, mutating,
       attempts, max_attempts, run_after, lease_owner, lease_expires_at,
       depends_on, correlation_id, user_id, last_error, created_at, updated_at, category_id, reclaims
FROM job
WHERE action_key = ?
  AND state IN ('PENDING', 'PENDING_RETRY', 'LEASED', 'RUNNING');

-- A duplicate request more urgent than the job it joins raises that job, while it still waits.
-- name: RaiseWaitingJobPriority :exec
UPDATE job SET priority = sqlc.arg(priority), updated_at = sqlc.arg(now)
WHERE id = sqlc.arg(id) AND priority < sqlc.arg(priority) AND state IN ('PENDING', 'PENDING_RETRY');

-- One conditional UPDATE ... RETURNING, so two dispatchers cannot hand the same
-- job to two workers.

-- name: ClaimJobs :many
UPDATE job
SET state = 'LEASED',
    lease_owner = sqlc.arg(lease_owner),
    lease_expires_at = sqlc.arg(lease_expires_at),
    updated_at = sqlc.arg(now)
WHERE id IN (
  SELECT candidate.id FROM job AS candidate
  WHERE candidate.pool = sqlc.arg(target_pool)
    AND candidate.state IN ('PENDING', 'PENDING_RETRY')
    AND candidate.run_after <= sqlc.arg(now)
    AND NOT EXISTS (SELECT 1 FROM job_task AS origin
                    JOIN task_pause ON task_pause.scope IN (origin.task_key, '*')
                    WHERE origin.job_id = candidate.id)
  ORDER BY candidate.priority DESC, candidate.run_after ASC
  LIMIT sqlc.arg(capacity)
)
RETURNING id, type, pool, action_key, priority, payload_json, state, mutating,
          attempts, max_attempts, run_after, lease_owner, lease_expires_at,
          depends_on, correlation_id, user_id, last_error, created_at, updated_at, category_id, reclaims;

-- name: StartJob :execrows
UPDATE job
SET state = 'RUNNING', attempts = attempts + 1, updated_at = ?
WHERE id = ? AND lease_owner = ? AND state = 'LEASED';

-- Renewal is conditional on still owning the lease. A worker whose lease was
-- reaped must not be able to take it back and race the worker that has it now.

-- name: RenewLease :execrows
UPDATE job
SET lease_expires_at = ?, updated_at = ?
WHERE id = ? AND lease_owner = ? AND state IN ('LEASED', 'RUNNING');

-- name: CompleteJob :execrows
UPDATE job
SET state = 'SUCCEEDED', lease_owner = NULL, lease_expires_at = NULL,
    last_error = NULL, updated_at = ?
WHERE id = ? AND lease_owner = ?;

-- name: FailJob :execrows
UPDATE job
SET state = 'FAILED', lease_owner = NULL, lease_expires_at = NULL,
    last_error = ?, updated_at = ?
WHERE id = ? AND lease_owner = ?;

-- name: RetryJob :execrows
UPDATE job
SET state = 'PENDING_RETRY', lease_owner = NULL, lease_expires_at = NULL,
    run_after = ?, last_error = ?, updated_at = ?
WHERE id = ? AND lease_owner = ?;

-- A run cut short by shutdown or a pause goes back to the queue without losing the attempt it never got to finish.
-- name: ReleaseInterruptedJob :execrows
UPDATE job
SET state = 'PENDING', attempts = CASE WHEN attempts > 0 THEN attempts - 1 ELSE 0 END,
    lease_owner = NULL, lease_expires_at = NULL, run_after = sqlc.arg(now),
    last_error = sqlc.arg(reason), updated_at = sqlc.arg(now)
WHERE id = sqlc.arg(id) AND lease_owner = sqlc.arg(lease_owner);

-- name: CancelJob :execrows
UPDATE job
SET state = 'CANCELLED', lease_owner = NULL, lease_expires_at = NULL,
    last_error = sqlc.arg(reason), updated_at = sqlc.arg(now)
WHERE id = sqlc.arg(id)
  AND state IN ('PENDING', 'PENDING_RETRY', 'LEASED', 'RUNNING');

-- Waiting jobs whose payload names a library: the library is gone, so the work is too. Scheduled jobs carry an empty payload.
-- name: CancelWaitingJobsOfCategory :execrows
UPDATE job
SET state = 'CANCELLED', last_error = sqlc.arg(reason), updated_at = sqlc.arg(now)
WHERE state IN ('PENDING', 'PENDING_RETRY')
  AND CAST(CASE WHEN json_valid(payload_json) THEN json_extract(payload_json, '$.category_id') END AS INTEGER) = CAST(sqlc.arg(category_id) AS INTEGER);

-- The reaper returns abandoned work to the queue. A crashed process therefore
-- self-heals with no manual cleanup, which is what makes restart recovery real.
-- The abandoned run gives its attempt back; a job reaped max_reclaims times fails.

-- name: ReclaimExpiredLeases :many
UPDATE job
SET state = CASE WHEN reclaims + 1 >= sqlc.arg(max_reclaims) THEN 'FAILED' ELSE 'PENDING_RETRY' END,
    attempts = CASE WHEN state = 'RUNNING' AND attempts > 0 THEN attempts - 1 ELSE attempts END,
    reclaims = reclaims + 1,
    lease_owner = NULL, lease_expires_at = NULL,
    last_error = sqlc.arg(reason), updated_at = sqlc.arg(now)
WHERE state IN ('LEASED', 'RUNNING') AND lease_expires_at <= sqlc.arg(now)
RETURNING id, type, pool, state, attempts, max_attempts, reclaims;

-- name: CloseReclaimedAttempts :exec
UPDATE job_attempt SET finished_at = sqlc.arg(now), outcome = 'reclaimed', error = sqlc.arg(reason)
WHERE finished_at IS NULL AND job_id IN (SELECT value FROM json_each(sqlc.arg(job_ids)));

-- Cursor pagination, never OFFSET (Invariant 32). The id tie-break is not optional:
-- updated_at is not unique. The first page passes Cursor.Bounds, so the range bound is a plain
-- comparison the index can seek on.

-- name: ListJobsPage :many
SELECT id, type, pool, action_key, priority, payload_json, state, mutating,
       attempts, max_attempts, run_after, lease_owner, lease_expires_at,
       depends_on, correlation_id, user_id, last_error, created_at, updated_at, category_id, reclaims
FROM job
-- In the query, not afterwards: filtering results returns short pages and
  -- breaks the cursor (Invariant 36).
WHERE ((category_id IS NULL AND sqlc.arg(include_system) = 1)
       OR category_id IN (SELECT value FROM json_each(sqlc.arg(visible_categories))))
  AND updated_at <= sqlc.arg(after_sort)
  AND (updated_at < sqlc.arg(after_sort) OR id < sqlc.arg(after_id))
ORDER BY updated_at DESC, id DESC
LIMIT sqlc.arg(page_size);

-- name: ListJobsPageInState :many
SELECT id, type, pool, action_key, priority, payload_json, state, mutating,
       attempts, max_attempts, run_after, lease_owner, lease_expires_at,
       depends_on, correlation_id, user_id, last_error, created_at, updated_at, category_id, reclaims
FROM job
-- In the query, not afterwards: filtering results returns short pages and
  -- breaks the cursor (Invariant 36).
WHERE state = sqlc.arg(state)
  AND ((category_id IS NULL AND sqlc.arg(include_system) = 1)
       OR category_id IN (SELECT value FROM json_each(sqlc.arg(visible_categories))))
  AND updated_at <= sqlc.arg(after_sort)
  AND (updated_at < sqlc.arg(after_sort) OR id < sqlc.arg(after_id))
ORDER BY updated_at DESC, id DESC
LIMIT sqlc.arg(page_size);

-- name: CountJobsByState :many
SELECT state, pool, count(*) AS total FROM job GROUP BY state, pool;

-- name: RecordAttemptStart :one
INSERT INTO job_attempt (job_id, attempt, lease_owner, started_at)
VALUES (?, ?, ?, ?)
RETURNING id, job_id, attempt, lease_owner, started_at, finished_at, outcome, error;

-- name: RecordAttemptFinish :exec
UPDATE job_attempt SET finished_at = ?, outcome = ?, error = ? WHERE id = ?;

-- name: ListAttempts :many
SELECT id, job_id, attempt, lease_owner, started_at, finished_at, outcome, error
FROM job_attempt WHERE job_id = ? ORDER BY attempt;

-- One bounded page of retention (Invariant 2).
-- name: DeleteFinishedJobsBefore :execrows
DELETE FROM job WHERE id IN (
  SELECT j.id FROM job j
  WHERE j.state IN ('SUCCEEDED', 'FAILED', 'CANCELLED') AND j.updated_at < sqlc.arg(before)
  LIMIT sqlc.arg(batch_size)
);

-- History (section 5.7). Appended after a library commit succeeds, never inside one.

-- name: AppendEvent :execlastid
INSERT INTO event_log (at, kind, subject_type, subject_id, user_id, correlation_id, data_json)
VALUES (?, ?, ?, ?, ?, ?, ?);

-- What happened to this album, in the order it happened. Cursor on id, never OFFSET
-- (Invariant 32); at is not unique, so it cannot page on its own.
-- name: ListEventsForSubject :many
SELECT id, at, kind, subject_type, subject_id, user_id, correlation_id, data_json
FROM event_log
WHERE subject_type = sqlc.arg(subject_type) AND subject_id = sqlc.arg(subject_id)
  AND (sqlc.arg(before_id) = 0 OR id < sqlc.arg(before_id))
ORDER BY id DESC
LIMIT sqlc.arg(page_size);

-- name: ListEventsByKind :many
SELECT id, at, kind, subject_type, subject_id, user_id, correlation_id, data_json
FROM event_log
WHERE kind = sqlc.arg(kind)
  AND (sqlc.arg(before_id) = 0 OR id < sqlc.arg(before_id))
ORDER BY id DESC
LIMIT sqlc.arg(page_size);

-- History and an album's page: several kinds, optionally one subject. json_each keeps the kind
-- list one parameter.
-- name: ListEventsOfKinds :many
SELECT id, at, kind, subject_type, subject_id, user_id, correlation_id, data_json
FROM event_log
WHERE kind IN (SELECT value FROM json_each(CAST(sqlc.arg(kinds) AS TEXT)))
  AND (CAST(sqlc.arg(subject_id) AS INTEGER) = 0
       OR (subject_type = sqlc.arg(subject_type) AND subject_id = sqlc.arg(subject_id)))
  AND id < sqlc.arg(before_id)
ORDER BY id DESC
LIMIT sqlc.arg(page_size);

-- Pruning is bounded per pass and resumable, so retention never becomes one enormous
-- transaction (Invariant 2).
-- name: PruneEventsBefore :execrows
DELETE FROM event_log
WHERE id IN (
  SELECT e.id FROM event_log e WHERE e.at < sqlc.arg(before) ORDER BY e.at LIMIT sqlc.arg(batch_size)
);

-- name: GetRetentionState :one
SELECT stream, pruned_through FROM retention_state WHERE stream = ?;

-- name: SetRetentionState :exec
INSERT INTO retention_state (stream, pruned_through)
VALUES (?, ?)
ON CONFLICT (stream) DO UPDATE SET pruned_through = excluded.pruned_through;

-- A restore leaves jobs referencing library rows that no longer exist, so unfinished
-- work is failed with the reason rather than retried into the same absence (ADR-15).
-- Batched for Invariant 2, and self-terminating once nothing unfinished is left.
-- name: FailUnfinishedJobsBatch :execrows
UPDATE job
SET state = 'FAILED', lease_owner = NULL, lease_expires_at = NULL,
    last_error = sqlc.arg(reason), updated_at = sqlc.arg(now)
WHERE id IN (
  SELECT j.id FROM job j
  WHERE j.state IN ('PENDING', 'PENDING_RETRY', 'LEASED', 'RUNNING')
  LIMIT sqlc.arg(batch_size)
);

-- Jobs of a pool that could be started now, for a long job deciding whether to give up its slot.
-- name: CountClaimableInPool :one
SELECT CAST(count(*) AS INTEGER) AS total
FROM job
WHERE pool = sqlc.arg(target_pool) AND state IN ('PENDING', 'PENDING_RETRY') AND run_after <= sqlc.arg(now)
  AND NOT EXISTS (SELECT 1 FROM job_task AS origin
                  JOIN task_pause ON task_pause.scope IN (origin.task_key, '*')
                  WHERE origin.job_id = job.id);

-- The longest single runs that began since a time, for the scheduler's overview; an unfinished run has no length yet.
-- name: ListLongestAttempts :many
SELECT j.type AS job_type, a.started_at AS started_at, CAST(a.finished_at - a.started_at AS INTEGER) AS seconds, COALESCE(a.outcome, '') AS outcome
FROM job_attempt a JOIN job j ON j.id = a.job_id
WHERE a.finished_at IS NOT NULL AND a.started_at >= ?
ORDER BY seconds DESC, a.id DESC
LIMIT ?;
