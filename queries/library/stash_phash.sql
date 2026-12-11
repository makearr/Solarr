-- Stash phashes of unplaced videos (migration 0147): the third recognition step after the name and the oshash.

-- Unplaced videos of the given roots with no phash attempt at their current size, oldest id first.
-- name: ListUnplacedVideoWithoutStashPhash :many
SELECT o.id, o.size_bytes, lp.root_folder_id, lp.rel_path
FROM identification_queue q
JOIN media_object o ON o.id = q.media_object_id
JOIN library_path lp ON lp.media_object_id = o.id AND lp.is_primary = 1 AND lp.missing_since IS NULL
WHERE o.kind = 'video' AND o.id > sqlc.arg(after_id)
  AND q.root_folder_id IN (SELECT value FROM json_each(sqlc.arg(root_folder_ids)))
  AND NOT EXISTS (SELECT 1 FROM media_object_stash_phash p WHERE p.media_object_id = o.id AND p.size_bytes = o.size_bytes)
ORDER BY o.id
LIMIT sqlc.arg(page_size);

-- name: CountUnplacedVideoWithoutStashPhash :one
SELECT CAST(count(*) AS INTEGER) AS total
FROM identification_queue q
JOIN media_object o ON o.id = q.media_object_id
JOIN library_path lp ON lp.media_object_id = o.id AND lp.is_primary = 1 AND lp.missing_since IS NULL
WHERE o.kind = 'video'
  AND q.root_folder_id IN (SELECT value FROM json_each(sqlc.arg(root_folder_ids)))
  AND NOT EXISTS (SELECT 1 FROM media_object_stash_phash p WHERE p.media_object_id = o.id AND p.size_bytes = o.size_bytes);

-- name: SetStashPhash :exec
INSERT INTO media_object_stash_phash (media_object_id, size_bytes, phash, attempted_at) VALUES (?, ?, ?, ?)
ON CONFLICT (media_object_id) DO UPDATE SET
  size_bytes = excluded.size_bytes, phash = excluded.phash, attempted_at = excluded.attempted_at;

-- The phash of a file the import already hashed, taken at its size now.
-- name: SetStashPhashOfCurrentSize :exec
INSERT INTO media_object_stash_phash (media_object_id, size_bytes, phash, attempted_at)
SELECT o.id, o.size_bytes, sqlc.arg(phash), sqlc.arg(attempted_at) FROM media_object o WHERE o.id = sqlc.arg(media_object_id)
ON CONFLICT (media_object_id) DO UPDATE SET
  size_bytes = excluded.size_bytes, phash = excluded.phash, attempted_at = excluded.attempted_at;

-- A hashed file is asked about again at the next retry of its library, not a day or a month later.
-- name: MarkUnidentifiedDue :exec
UPDATE identification_queue SET next_try_at = 0 WHERE media_object_id = ?;

-- The phashes of a root's files at these paths, taken of the bytes they hold now.
-- name: ListStashPhashesAt :many
SELECT lp.rel_path, p.phash
FROM library_path lp
JOIN media_object o ON o.id = lp.media_object_id
JOIN media_object_stash_phash p ON p.media_object_id = o.id AND p.size_bytes = o.size_bytes
WHERE lp.root_folder_id = sqlc.arg(root_folder_id) AND lp.missing_since IS NULL AND p.phash IS NOT NULL
  AND lp.rel_path IN (SELECT value FROM json_each(sqlc.arg(rel_paths)));
