-- name: ListColdWorks :many
SELECT DISTINCT work_id FROM desired_item WHERE category_id = sqlc.arg(category_id) AND work_id > sqlc.arg(after_id)
ORDER BY work_id LIMIT sqlc.arg(page);

-- name: ListColdFiles :many
SELECT d.id AS item_id, d.monitored, f.media_ref, o.id AS media_object_id, o.size_bytes, o.quick_hash, f.added_at, lp.root_folder_id, lp.rel_path
FROM desired_item d
JOIN desired_item_file f ON f.desired_item_id = d.id AND f.role = 'primary'
JOIN media_object o ON o.id = f.media_object_id
JOIN library_path lp ON lp.media_object_id = o.id AND lp.is_primary = 1 AND lp.missing_since IS NULL
WHERE d.work_id = sqlc.arg(work_id) AND d.category_id = sqlc.arg(category_id)
ORDER BY d.id, f.media_ref, o.id;

-- name: ListColdParts :many
SELECT c.desired_item_id, c.media_ref, c.size_bytes, c.added_at, c.was_monitored
FROM cold_part c JOIN desired_item d ON d.id = c.desired_item_id
WHERE d.work_id = sqlc.arg(work_id) AND d.category_id = sqlc.arg(category_id)
ORDER BY c.desired_item_id, c.media_ref;

-- name: ListColdWatch :many
SELECT part_id, CAST(MAX(played) AS INTEGER) AS played,
  CAST(MAX(CASE WHEN played = 0 AND position_ms > 0 THEN 1 ELSE 0 END) AS INTEGER) AS started,
  CAST(COALESCE(MAX(last_played_at), 0) AS INTEGER) AS last_played_at
FROM playback_state WHERE work_id = ? GROUP BY part_id ORDER BY part_id;

-- name: InsertColdPart :exec
INSERT INTO cold_part (desired_item_id, media_ref, size_bytes, added_at, was_monitored, left_at) VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT (desired_item_id, media_ref) DO NOTHING;

-- name: DeleteColdPart :exec
DELETE FROM cold_part WHERE desired_item_id = ? AND media_ref = ?;

-- name: CountColdParts :one
SELECT COUNT(*) FROM cold_part WHERE desired_item_id = ?;

-- name: CountColdPin :one
SELECT COUNT(*) FROM cold_pin WHERE work_id = ?;

-- name: InsertColdPin :exec
INSERT INTO cold_pin (work_id) VALUES (?) ON CONFLICT (work_id) DO NOTHING;

-- name: DeleteColdPin :exec
DELETE FROM cold_pin WHERE work_id = ?;

-- name: CountConvertingFile :one
SELECT COUNT(*) FROM transcode_item WHERE media_object_id = ? AND (state = 'running' OR replace_stage <> '');

-- A part that left is fetched again when it comes back, so what was fetched before is forgotten.
-- name: ForgetColdFetches :exec
DELETE FROM peer_fetch WHERE desired_item_id = ?;

-- Items the paired instance may hold something of that is neither here nor recorded as away: nothing here at all, still
-- wanted, or fewer parts known here and away than the peer has files.
-- name: ListColdNeverArrived :many
SELECT d.id FROM desired_item d
JOIN peer_work p ON p.work_id = d.work_id AND p.peer_id = sqlc.arg(peer_id) AND p.their_files > 0
WHERE d.category_id = sqlc.arg(category_id) AND d.id > sqlc.arg(after_id)
  AND ((NOT EXISTS (SELECT 1 FROM desired_item_file f WHERE f.desired_item_id = d.id)
        AND NOT EXISTS (SELECT 1 FROM cold_part c WHERE c.desired_item_id = d.id))
    OR (d.monitored = 1 AND d.state IN ('MISSING', 'PARTIAL'))
    OR p.their_files > (SELECT COUNT(*) FROM desired_item i JOIN desired_item_file f ON f.desired_item_id = i.id AND f.role = 'primary' WHERE i.work_id = d.work_id)
                     + (SELECT COUNT(*) FROM desired_item i JOIN cold_part c ON c.desired_item_id = i.id WHERE i.work_id = d.work_id))
ORDER BY d.id LIMIT sqlc.arg(page);

-- Parts recorded as away whose work the paired instance was last seen without any file of.
-- name: ListColdGone :many
SELECT c.desired_item_id, d.work_id, c.media_ref, c.was_monitored FROM cold_part c
JOIN desired_item d ON d.id = c.desired_item_id
WHERE d.category_id = sqlc.arg(category_id)
  AND EXISTS (SELECT 1 FROM peer_work p WHERE p.work_id = d.work_id AND p.peer_id = sqlc.arg(peer_id) AND p.their_files_at >= 0)
  AND NOT EXISTS (SELECT 1 FROM peer_work p WHERE p.work_id = d.work_id AND p.peer_id = sqlc.arg(peer_id) AND p.their_files > 0)
  AND NOT EXISTS (SELECT 1 FROM desired_item_file f WHERE f.desired_item_id = c.desired_item_id AND f.media_ref = c.media_ref)
ORDER BY c.desired_item_id, c.media_ref LIMIT sqlc.arg(page);

-- name: ListColdRefsOfWork :many
SELECT c.media_ref FROM cold_part c JOIN desired_item d ON d.id = c.desired_item_id WHERE d.work_id = ?;

-- name: CountElsewhereWork :one
SELECT COUNT(*) FROM work_elsewhere WHERE work_id = ?;
