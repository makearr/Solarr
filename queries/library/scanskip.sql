-- A full rescan leaves a file alone when its path, size and modification time are those of an object that is measured and attached.

-- name: ListUnchangedAttachedPaths :many
-- files_json is [{"p": rel_path, "s": size, "m": mtime_ns}]; a path marked missing, queued for identification or held is not unchanged.
SELECT lp.rel_path
FROM json_each(sqlc.arg(files_json)) AS wanted
JOIN library_path lp ON lp.root_folder_id = sqlc.arg(root_folder_id) AND lp.rel_path = json_extract(wanted.value, '$.p')
JOIN media_object mo ON mo.id = lp.media_object_id
WHERE lp.mtime_ns <> 0
  AND lp.mtime_ns = CAST(json_extract(wanted.value, '$.m') AS INTEGER)
  AND mo.size_bytes = CAST(json_extract(wanted.value, '$.s') AS INTEGER)
  AND mo.measured_attributes_id IS NOT NULL
  AND lp.missing_since IS NULL
  AND EXISTS (SELECT 1 FROM work_file wf WHERE wf.media_object_id = mo.id)
  AND NOT EXISTS (SELECT 1 FROM identification_queue q WHERE q.media_object_id = mo.id)
  AND NOT EXISTS (SELECT 1 FROM identification_hold h WHERE h.media_object_id = mo.id);

-- name: TouchPathsSeen :exec
-- The paths a rescan skipped were still there: seen now, so the missing sweep leaves them.
UPDATE library_path SET last_seen_at = sqlc.arg(seen_at)
WHERE root_folder_id = sqlc.arg(root_folder_id) AND rel_path IN (SELECT value FROM json_each(sqlc.arg(rel_paths_json)));

-- name: SetLibraryPathMtime :exec
UPDATE library_path SET mtime_ns = sqlc.arg(mtime_ns) WHERE root_folder_id = sqlc.arg(root_folder_id) AND rel_path = sqlc.arg(rel_path);

-- name: ListHeldPaths :many
-- Of the given paths of a root, those whose file a person took the match back of.
SELECT lp.rel_path
FROM library_path lp
JOIN identification_hold h ON h.media_object_id = lp.media_object_id
WHERE lp.root_folder_id = sqlc.arg(root_folder_id) AND lp.rel_path IN (SELECT value FROM json_each(sqlc.arg(rel_paths_json)));

-- name: ListObjectsUnderDirectory :many
-- The files whose primary path is directly in, or (recursive = 1) anywhere below, a directory of a root; '' is the root itself.
SELECT lp.media_object_id, lp.rel_path
FROM library_path lp
WHERE lp.root_folder_id = sqlc.arg(root_folder_id) AND lp.is_primary = 1 AND lp.missing_since IS NULL
  AND lp.media_object_id > sqlc.arg(after_id)
  AND (sqlc.arg(directory) = '' OR substr(lp.rel_path, 1, length(sqlc.arg(directory)) + 1) = sqlc.arg(directory) || '/')
  AND (sqlc.arg(recursive) = 1
       OR instr(substr(lp.rel_path, length(sqlc.arg(directory)) + CASE WHEN sqlc.arg(directory) = '' THEN 1 ELSE 2 END), '/') = 0)
ORDER BY lp.media_object_id
LIMIT sqlc.arg(page_size);

-- name: HoldIdentification :exec
INSERT INTO identification_hold (media_object_id, held_at) VALUES (?, ?)
ON CONFLICT (media_object_id) DO UPDATE SET held_at = excluded.held_at;

-- name: ReleaseIdentificationHold :exec
DELETE FROM identification_hold WHERE media_object_id = ?;
