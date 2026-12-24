-- name: GetFindingFor :one
SELECT id, check_key, subject_kind, subject_id, root_folder_id, subject_label, work_id, state, evidence_json, created_at, evaluated_at, resolved_at, resolution, batch_id, asked_at
FROM finding WHERE check_key = ? AND subject_kind = ? AND subject_id = ?;

-- name: GetFinding :one
SELECT id, check_key, subject_kind, subject_id, root_folder_id, subject_label, work_id, state, evidence_json, created_at, evaluated_at, resolved_at, resolution, batch_id, asked_at
FROM finding WHERE id = ?;

-- name: InsertFinding :exec
INSERT INTO finding (check_key, subject_kind, subject_id, root_folder_id, subject_label, work_id, state, evidence_json, created_at, evaluated_at)
VALUES (sqlc.arg(check_key), sqlc.arg(subject_kind), sqlc.arg(subject_id), sqlc.arg(root_folder_id), sqlc.arg(subject_label), sqlc.arg(work_id), 'open', sqlc.arg(evidence_json), sqlc.arg(now), sqlc.arg(now));

-- name: UpdateFindingSeen :exec
UPDATE finding SET root_folder_id = sqlc.arg(root_folder_id), subject_label = sqlc.arg(subject_label), work_id = sqlc.arg(work_id), state = sqlc.arg(state), evidence_json = sqlc.arg(evidence_json), evaluated_at = sqlc.arg(now),
  resolved_at = sqlc.arg(resolved_at), resolution = sqlc.arg(resolution), batch_id = sqlc.arg(batch_id)
WHERE id = sqlc.arg(id);

-- One ask covers every open problem of the album it fixes by asking.
-- name: SetFindingsAsked :exec
UPDATE finding SET asked_at = sqlc.arg(asked_at)
WHERE subject_kind = 'work' AND subject_id = sqlc.arg(subject_id) AND state = 'open';

-- name: SetFindingState :execrows
UPDATE finding SET state = sqlc.arg(state), resolved_at = sqlc.arg(resolved_at), resolution = sqlc.arg(resolution), batch_id = sqlc.arg(batch_id), evaluated_at = sqlc.arg(now)
WHERE id = sqlc.arg(id) AND state = sqlc.arg(was);

-- A page of findings, newest first; check_keys and root_folder_ids are JSON lists, both required.
-- name: ListFindings :many
SELECT id, check_key, subject_kind, subject_id, root_folder_id, subject_label, work_id, state, evidence_json, created_at, evaluated_at, resolved_at, resolution, batch_id, asked_at
FROM finding
WHERE state = sqlc.arg(state) AND id < sqlc.arg(before_id)
  AND check_key IN (SELECT value FROM json_each(sqlc.arg(check_keys)))
  AND root_folder_id IN (SELECT value FROM json_each(sqlc.arg(root_folder_ids)))
  AND (sqlc.arg(only_work) = 0 OR work_id = sqlc.arg(only_work))
ORDER BY id DESC
LIMIT sqlc.arg(page_size);

-- name: ListFindingsByBatch :many
SELECT id, check_key, subject_kind, subject_id, root_folder_id, subject_label, work_id, state, evidence_json, created_at, evaluated_at, resolved_at, resolution, batch_id, asked_at
FROM finding WHERE batch_id = sqlc.arg(batch_id) AND batch_id <> '' AND state = 'fixed' AND id > sqlc.arg(after_id)
ORDER BY id
LIMIT sqlc.arg(page_size);

-- The findings about one file in a state.
-- name: ListFileFindings :many
SELECT id, check_key, subject_kind, subject_id, root_folder_id, subject_label, work_id, state, evidence_json, created_at, evaluated_at, resolved_at, resolution, batch_id, asked_at
FROM finding WHERE subject_kind = 'file' AND subject_id = sqlc.arg(subject_id) AND state = sqlc.arg(state)
ORDER BY id;

-- The open counts per check over the roots, from the counters the finding triggers keep.
-- name: CountOpenFindings :many
SELECT metric, CAST(COALESCE(SUM(value), 0) AS INTEGER) AS total
FROM counter
WHERE scope IN (SELECT 'findings:' || value FROM json_each(sqlc.arg(root_folder_ids))) AND value > 0
GROUP BY metric
ORDER BY metric;

-- The release a file arrived from, newest first, so a fix can block it.
-- name: GetFileRelease :one
SELECT a.indexer_id, a.candidate_guid, a.content_hash, a.candidate_title, a.desired_item_id
FROM acquisition_file af JOIN acquisition a ON a.id = af.acquisition_id
WHERE af.media_object_id = ?
ORDER BY a.id DESC
LIMIT 1;

-- name: GetFileIdentity :one
SELECT size_bytes, quick_hash, oshash FROM media_object WHERE id = ?;

-- A dismissal outlives its file: the same path read again under a new id keeps it.
-- name: AdoptDismissedFinding :exec
UPDATE finding SET subject_id = sqlc.arg(subject_id)
WHERE check_key = sqlc.arg(check_key) AND subject_kind = 'file' AND root_folder_id = sqlc.arg(root_folder_id) AND subject_label = sqlc.arg(subject_label)
  AND state = 'dismissed' AND NOT EXISTS (SELECT 1 FROM media_object o WHERE o.id = finding.subject_id);
