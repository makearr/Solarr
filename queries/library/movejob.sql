-- ADR-51 (migration 0020). Column lists follow table order, or sqlc stops
-- reusing models.

-- name: CreateMoveJob :one
INSERT INTO move_job (reason, source_root_id, state, files_total, bytes_total, plan_json, created_at, category_id)
VALUES (sqlc.arg(reason), sqlc.arg(source_root_id), 'PLANNED', sqlc.arg(files_total),
        sqlc.arg(bytes_total), sqlc.arg(plan_json), sqlc.arg(created_at), sqlc.arg(category_id))
RETURNING id, reason, source_root_id, state, files_total, files_done, bytes_total, bytes_done,
          plan_json, created_at, finished_at, error, category_id;

-- The plan is one value of tens of megabytes for a big library, so the job's own reads leave it out: the running job
-- re-reads its state after every file, and a list of jobs would carry every past plan.
-- name: GetMoveJob :one
SELECT id, reason, source_root_id, state, files_total, files_done, bytes_total, bytes_done,
       created_at, finished_at, error, category_id
FROM move_job WHERE id = ?;

-- name: GetMoveJobPlan :one
SELECT plan_json FROM move_job WHERE id = ?;

-- name: ListMoveJobs :many
SELECT id, reason, source_root_id, state, files_total, files_done, bytes_total, bytes_done,
       created_at, finished_at, error, category_id
FROM move_job
WHERE sqlc.arg(filter_by_state) = 0 OR state = sqlc.arg(state)
ORDER BY created_at DESC;

-- name: SetMoveJobRunning :exec
UPDATE move_job SET state = 'RUNNING' WHERE id = ?;

-- Pause, resume and cancel say how many rows changed so a job in the wrong state is told apart from a missing one.
-- name: PauseMoveJob :execrows
UPDATE move_job SET state = 'PAUSED' WHERE id = ? AND state IN ('PLANNED', 'RUNNING');

-- name: ResumeMoveJob :execrows
UPDATE move_job SET state = 'RUNNING' WHERE id = ? AND state = 'PAUSED';

-- name: CancelMoveJob :execrows
UPDATE move_job SET state = 'CANCELLED', finished_at = sqlc.arg(finished_at)
WHERE id = sqlc.arg(id) AND state IN ('PLANNED', 'RUNNING', 'PAUSED');

-- name: FinishMoveJob :exec
-- A finished job's plan is dropped: its items and counts say what happened, and nothing can resume it.
UPDATE move_job SET state = sqlc.arg(state), finished_at = sqlc.arg(finished_at), error = sqlc.arg(error),
       plan_json = CASE WHEN sqlc.arg(state) = 'DONE' THEN '' ELSE plan_json END
WHERE id = sqlc.arg(id);

-- One row per call, looped inside one transaction by the caller (the same
-- shape ImportSessions.AddUnits already uses) -- modernc's sqlite driver
-- does not support :copyfrom (pgx/mysql only).
-- name: InsertMoveItem :exec
INSERT INTO move_item (move_job_id, media_object_id, affinity_key, dest_root_id, dest_rel_path, bytes, state, keep_source, source_root_id, source_rel_path)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- Oldest (insertion order, via rowid on a WITHOUT ROWID table's own implicit
-- ordering by the primary key) pending item first -- Apply works through a
-- job's own items one at a time, resumable: a restart just asks again.
-- name: NextPendingMoveItem :one
SELECT move_job_id, media_object_id, affinity_key, dest_root_id, dest_rel_path, bytes, state, error, keep_source, source_root_id, source_rel_path
FROM move_item WHERE move_job_id = ? AND state != 'DONE' AND state != 'FAILED'
ORDER BY media_object_id LIMIT 1;

-- name: SetMoveItemState :exec
UPDATE move_item SET state = sqlc.arg(state), error = sqlc.arg(error)
WHERE move_job_id = sqlc.arg(move_job_id) AND media_object_id = sqlc.arg(media_object_id);

-- Adds an item to its job's totals the first time it is done; run before the item's state is set.
-- name: CountMoveItemDone :exec
UPDATE move_job SET files_done = files_done + 1,
  bytes_done = bytes_done + (SELECT mi.bytes FROM move_item mi
                             WHERE mi.move_job_id = sqlc.arg(move_job_id) AND mi.media_object_id = sqlc.arg(media_object_id))
WHERE id = sqlc.arg(move_job_id)
  AND EXISTS (SELECT 1 FROM move_item mi
              WHERE mi.move_job_id = sqlc.arg(move_job_id) AND mi.media_object_id = sqlc.arg(media_object_id) AND mi.state <> 'DONE');

-- Counts the totals afresh from move_item when a job finishes, repairing any drift.
-- name: RecomputeMoveJobProgress :exec
UPDATE move_job SET
  files_done = (SELECT COUNT(*) FROM move_item mi WHERE mi.move_job_id = sqlc.arg(move_job_id) AND mi.state = 'DONE'),
  bytes_done = (SELECT COALESCE(SUM(mi.bytes), 0) FROM move_item mi
                WHERE mi.move_job_id = sqlc.arg(move_job_id) AND mi.state = 'DONE')
WHERE id = sqlc.arg(move_job_id);

-- name: ListMoveItems :many
SELECT move_job_id, media_object_id, affinity_key, dest_root_id, dest_rel_path, bytes, state, error, keep_source, source_root_id, source_rel_path
FROM move_item WHERE move_job_id = ? ORDER BY media_object_id;

-- name: InsertMoveItemCompanion :exec
INSERT INTO move_item_companion (move_job_id, media_object_id, source_rel_path, dest_rel_path) VALUES (?, ?, ?, ?);

-- name: ListMoveItemCompanions :many
SELECT move_job_id, media_object_id, source_rel_path, dest_rel_path
FROM move_item_companion WHERE move_job_id = ? AND media_object_id = ? ORDER BY source_rel_path;

-- name: SetMoveItemDestination :exec
UPDATE move_item SET dest_rel_path = ? WHERE move_job_id = ? AND media_object_id = ?;

-- name: SetMoveItemCompanionDestination :exec
UPDATE move_item_companion SET dest_rel_path = ? WHERE move_job_id = ? AND media_object_id = ? AND source_rel_path = ?;

-- name: SetMoveJobLibraryChange :exec
INSERT INTO move_job_library_change (move_job_id, change_json) VALUES (?, ?)
ON CONFLICT (move_job_id) DO UPDATE SET change_json = excluded.change_json;

-- name: GetMoveJobLibraryChange :one
SELECT change_json FROM move_job_library_change WHERE move_job_id = ?;

-- name: DeleteMoveJobLibraryChange :exec
DELETE FROM move_job_library_change WHERE move_job_id = ?;

-- name: ListMoveJobLibraryChanges :many
SELECT move_job_id, change_json FROM move_job_library_change ORDER BY move_job_id;
