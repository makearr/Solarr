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

-- The work and part of a wanted item, as paired instances are asked about it.
-- name: PeerWantedItem :one
SELECT w.media_type, d.work_id, d.media_ref, d.category_id, d.state FROM desired_item d JOIN work w ON w.id = d.work_id WHERE d.id = ?;

-- name: ListWorkExternalIDsByType :many
SELECT e.work_id FROM work_external_id e JOIN work w ON w.id = e.work_id
WHERE e.provider = sqlc.arg(provider) AND e.external_id = sqlc.arg(external_id) AND w.media_type = sqlc.arg(media_type);

-- name: ListPeerItems :many
SELECT id FROM desired_item
WHERE work_id = sqlc.arg(work_id) AND media_ref = sqlc.arg(media_ref) AND category_id IN (SELECT value FROM json_each(sqlc.arg(category_ids)));

-- name: ListPeerItemFiles :many
SELECT o.id, o.size_bytes, o.quick_hash, f.media_ref, lp.root_folder_id, lp.rel_path
FROM desired_item_file f
JOIN media_object o ON o.id = f.media_object_id
JOIN library_path lp ON lp.media_object_id = o.id AND lp.is_primary = 1 AND lp.missing_since IS NULL
WHERE f.desired_item_id = sqlc.arg(desired_item_id) AND f.role = 'primary'
ORDER BY o.id, f.media_ref;

-- name: SetPeerWait :exec
INSERT INTO peer_wait (desired_item_id, peer_id, reason, since) VALUES (?, ?, ?, ?)
ON CONFLICT (desired_item_id) DO UPDATE SET
  since = CASE WHEN peer_wait.peer_id = excluded.peer_id AND peer_wait.reason = excluded.reason THEN peer_wait.since ELSE excluded.since END,
  peer_id = excluded.peer_id, reason = excluded.reason;

-- name: GetPeerWait :one
SELECT desired_item_id, peer_id, reason, since FROM peer_wait WHERE desired_item_id = ?;

-- name: DeletePeerWait :exec
DELETE FROM peer_wait WHERE desired_item_id = ?;

-- name: DeletePeerWaitsOfPeer :exec
DELETE FROM peer_wait WHERE peer_id = ?;

-- name: InsertPeerFetch :exec
INSERT INTO peer_fetch (desired_item_id, peer_id, peer_media_object_id, peer_root_id, rel_path, size_bytes, quick_hash, state, created_at, updated_at)
VALUES (sqlc.arg(desired_item_id), sqlc.arg(peer_id), sqlc.arg(peer_media_object_id), sqlc.arg(peer_root_id), sqlc.arg(rel_path),
        sqlc.arg(size_bytes), sqlc.arg(quick_hash), 'wanted', sqlc.arg(at), sqlc.arg(at))
ON CONFLICT (desired_item_id, size_bytes, quick_hash) DO NOTHING;

-- name: ListPeerFetches :many
SELECT id, desired_item_id, peer_id, peer_media_object_id, peer_root_id, rel_path, size_bytes, quick_hash, state, attempts, last_error, created_at, updated_at
FROM peer_fetch WHERE desired_item_id = ? ORDER BY id;

-- name: ListItemsWithImportingFetches :many
SELECT DISTINCT desired_item_id FROM peer_fetch WHERE state = 'importing' AND desired_item_id > sqlc.arg(after_id) ORDER BY desired_item_id LIMIT sqlc.arg(page);

-- name: SetPeerFetchState :exec
UPDATE peer_fetch SET state = sqlc.arg(state), attempts = attempts + sqlc.arg(tried), last_error = sqlc.arg(last_error), updated_at = sqlc.arg(at) WHERE id = sqlc.arg(id);

-- name: DeletePeerFetchesOfPeer :exec
DELETE FROM peer_fetch WHERE peer_id = ? AND state IN ('wanted', 'importing');
