-- The journal of files being placed (migration 0150): written ahead of each file, removed with the unit's decision.

-- name: InsertPlacingFile :exec
INSERT INTO placing_file (run, dest_path, source_path, root_folder_id, rel_path, size_bytes, quick_hash, path_known)
VALUES (sqlc.arg(run), sqlc.arg(dest_path), sqlc.arg(source_path), sqlc.arg(root_folder_id), sqlc.arg(rel_path),
        sqlc.arg(size_bytes), sqlc.arg(quick_hash),
        EXISTS (SELECT 1 FROM library_path p WHERE p.root_folder_id = sqlc.arg(root_folder_id) AND p.rel_path = sqlc.arg(rel_path)))
ON CONFLICT (run, dest_path) DO UPDATE SET source_path = excluded.source_path, size_bytes = excluded.size_bytes,
  quick_hash = excluded.quick_hash;

-- name: ListPlacingFiles :many
SELECT run, dest_path, source_path, root_folder_id, rel_path, size_bytes, quick_hash, path_known
FROM placing_file ORDER BY run, dest_path;

-- name: DeletePlacingFile :exec
DELETE FROM placing_file WHERE run = ? AND dest_path = ?;

-- name: DeletePlacingFiles :exec
DELETE FROM placing_file WHERE run = ?;

-- name: DeleteAllPlacingFiles :exec
DELETE FROM placing_file;

-- name: DeleteAllPlacingMade :exec
DELETE FROM placing_made;

-- name: InsertPlacingMade :exec
INSERT INTO placing_made (run, kind, made_id, work_id) VALUES (?, ?, ?, ?)
ON CONFLICT (run, kind, made_id) DO UPDATE SET work_id = excluded.work_id;

-- name: ListPlacingMade :many
SELECT run, kind, made_id, work_id FROM placing_made ORDER BY run, kind, made_id;

-- An item of the work that the run did not make: someone else wants the work by now.
-- name: WorkHasItemOfOthers :one
SELECT CAST(EXISTS (
  SELECT 1 FROM desired_item d WHERE d.work_id = sqlc.arg(work_id)
    AND d.id NOT IN (SELECT m.made_id FROM placing_made m WHERE m.run = sqlc.arg(run) AND m.kind = 'item')) AS INTEGER) AS held;

-- name: DeletePlacingMade :exec
DELETE FROM placing_made WHERE run = ? AND kind = ? AND made_id = ?;

-- name: DeletePlacingMadeOfRun :exec
DELETE FROM placing_made WHERE run = ?;

-- name: MarkLibraryPathMissing :exec
UPDATE library_path SET missing_since = sqlc.arg(missing_since) WHERE id = sqlc.arg(id) AND missing_since IS NULL;
