-- What the library keeps about paired instances.

-- name: DeletePeerWorks :execrows
DELETE FROM peer_work WHERE (peer_id, peer_work_id) IN
  (SELECT p.peer_id, p.peer_work_id FROM peer_work p WHERE p.peer_id = sqlc.arg(peer_id) ORDER BY p.peer_work_id LIMIT sqlc.arg(page));

-- name: ListLibraryWorkIDs :many
SELECT DISTINCT work_id FROM desired_item WHERE category_id = sqlc.arg(category_id) ORDER BY work_id;

-- name: CountLibraryWorks :one
SELECT CAST(COUNT(DISTINCT work_id) AS INTEGER) AS total FROM desired_item WHERE category_id = sqlc.arg(category_id);

-- name: ListLibrariesOfWorks :many
SELECT DISTINCT work_id, category_id FROM desired_item WHERE work_id IN (SELECT value FROM json_each(sqlc.arg(work_ids)));

-- The keys a paired instance is asked about these files by.
-- name: ListFileKeys :many
SELECT id, size_bytes, quick_hash FROM media_object WHERE id IN (SELECT value FROM json_each(sqlc.arg(ids)));

-- What was computed of the files with these quick hashes in these roots.
-- name: ListFileFacts :many
SELECT o.id, o.size_bytes, o.quick_hash, h.phash, f.audio_fp,
       v.algorithm_version, v.has_frame, v.has_sheet
FROM media_object o
JOIN library_path lp ON lp.media_object_id = o.id AND lp.missing_since IS NULL
LEFT JOIN media_object_stash_phash h ON h.media_object_id = o.id AND h.size_bytes = o.size_bytes
LEFT JOIN media_object_fingerprint f ON f.media_object_id = o.id
LEFT JOIN video_preview v ON v.media_object_id = o.id
WHERE o.quick_hash IN (SELECT value FROM json_each(sqlc.arg(quick_hashes)))
  AND lp.root_folder_id IN (SELECT value FROM json_each(sqlc.arg(root_folder_ids)))
ORDER BY o.id;
