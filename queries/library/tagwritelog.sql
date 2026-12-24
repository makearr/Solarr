-- name: InsertTagWrite :exec
INSERT INTO tag_write_log (run_id, media_object_id, root_folder_id, rel_path, field, before, after, at, audio)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: AddTagRun :exec
INSERT INTO tag_write_run (run_id, root_folder_id, kind, files, fields, at)
VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT (run_id, root_folder_id) DO UPDATE SET
  files = files + excluded.files, fields = fields + excluded.fields, at = excluded.at;

-- One file less, for a write that never reached the library; the run keeps its time.
-- name: TakeBackTagRunFile :exec
UPDATE tag_write_run SET files = files - 1, fields = fields - sqlc.arg(writes)
WHERE run_id = sqlc.arg(run_id) AND root_folder_id = sqlc.arg(root_folder_id);

-- A scan moved this path to an object of its own, such as a tagged copy split off a download: its history goes along.
-- name: MoveTagWritesToObject :exec
UPDATE tag_write_log SET media_object_id = sqlc.arg(media_object_id)
WHERE media_object_id = sqlc.arg(previous_object_id) AND root_folder_id = sqlc.arg(root_folder_id) AND rel_path = sqlc.arg(rel_path);

-- What was written to a file before, by its id or by the place it sits, oldest first.
-- name: ListTagWritesOfFile :many
SELECT l.media_object_id, l.field, l.after, l.audio, r.kind FROM tag_write_log l
JOIN tag_write_run r ON r.run_id = l.run_id AND r.root_folder_id = l.root_folder_id
WHERE l.media_object_id = sqlc.arg(media_object_id)
   OR (l.root_folder_id = sqlc.arg(root_folder_id) AND l.rel_path = sqlc.arg(rel_path))
ORDER BY l.id;

-- name: CountTagWritesOfRunFile :one
SELECT CAST(COUNT(*) AS INTEGER) AS writes FROM tag_write_log
WHERE run_id = sqlc.arg(run_id) AND root_folder_id = sqlc.arg(root_folder_id) AND media_object_id = sqlc.arg(media_object_id);

-- name: DeleteTagWritesOfRunFile :exec
DELETE FROM tag_write_log
WHERE run_id = sqlc.arg(run_id) AND root_folder_id = sqlc.arg(root_folder_id) AND media_object_id = sqlc.arg(media_object_id);

-- name: ListTagRuns :many
SELECT id, run_id, root_folder_id, kind, files, fields, undone, at FROM tag_write_run
WHERE id < sqlc.arg(before_id) AND fields > 0 AND root_folder_id IN (SELECT value FROM json_each(sqlc.arg(root_folder_ids)))
ORDER BY id DESC
LIMIT sqlc.arg(page_size);

-- name: SumTagWritesSince :one
SELECT CAST(COALESCE(SUM(fields - undone), 0) AS INTEGER) AS fields, CAST(COALESCE(SUM(files), 0) AS INTEGER) AS files
FROM tag_write_run
WHERE at >= sqlc.arg(since) AND root_folder_id IN (SELECT value FROM json_each(sqlc.arg(root_folder_ids)));

-- name: ListTagWritesOfRun :many
SELECT id, run_id, media_object_id, root_folder_id, rel_path, field, before, after, at, undone_at, audio, replaced FROM tag_write_log
WHERE run_id = sqlc.arg(run_id) AND root_folder_id = sqlc.arg(root_folder_id) AND id > sqlc.arg(after_id)
ORDER BY id
LIMIT sqlc.arg(page_size);

-- name: SetTagWriteUndone :execrows
UPDATE tag_write_log SET undone_at = sqlc.arg(undone_at), replaced = 0
WHERE id = sqlc.arg(id) AND (undone_at = 0) = (sqlc.arg(undone_at) <> 0);

-- name: SetTagWriteReplaced :exec
UPDATE tag_write_log SET replaced = 1 WHERE id = ?;

-- name: CountTagRunUndone :exec
UPDATE tag_write_run SET undone = undone + sqlc.arg(change)
WHERE run_id = sqlc.arg(run_id) AND root_folder_id = sqlc.arg(root_folder_id);

-- name: CurrentPathOfTagWrite :one
SELECT rel_path FROM library_path
WHERE media_object_id = sqlc.arg(media_object_id) AND root_folder_id = sqlc.arg(root_folder_id) AND missing_since IS NULL
ORDER BY is_primary DESC, id LIMIT 1;

-- The present files of one work, for the retag preview.
-- name: ListWorkTagFiles :many
SELECT lp.media_object_id, lp.root_folder_id, lp.rel_path FROM work_file f
JOIN library_path lp ON lp.media_object_id = f.media_object_id
WHERE f.work_id = sqlc.arg(work_id) AND lp.missing_since IS NULL
ORDER BY lp.rel_path, lp.id;
