-- What media server users have played. Column lists follow table order.

-- name: UpsertPlaybackState :exec
INSERT INTO playback_state (server_id, server_user_id, work_id, part_id, played, play_count, position_ms, duration_ms, last_played_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (server_id, server_user_id, work_id, part_id) DO UPDATE SET
  played = excluded.played, play_count = excluded.play_count, position_ms = excluded.position_ms,
  duration_ms = excluded.duration_ms, last_played_at = excluded.last_played_at, updated_at = excluded.updated_at;

-- name: GetPlaybackSince :one
SELECT since FROM playback_sync WHERE server_id = ? AND server_user_id = ?;

-- name: SetPlaybackSince :exec
INSERT INTO playback_sync (server_id, server_user_id, since) VALUES (?, ?, ?)
ON CONFLICT (server_id, server_user_id) DO UPDATE SET since = excluded.since;

-- name: DeletePlaybackSyncOf :exec
DELETE FROM playback_sync WHERE server_id = ?;

-- name: DeletePlaybackStateChunk :execrows
DELETE FROM playback_state WHERE (server_id, server_user_id, work_id, part_id) IN (
  SELECT p.server_id, p.server_user_id, p.work_id, p.part_id FROM playback_state p WHERE p.server_id = ? LIMIT 200);

-- name: ResolvePlaybackFile :one
SELECT wf.work_id,
  CAST(COALESCE((SELECT wp.id FROM desired_item_file dif
    JOIN desired_item di ON di.id = dif.desired_item_id
    JOIN work_part wp ON wp.work_id = di.work_id AND wp.media_ref = COALESCE(NULLIF(dif.media_ref, ''), di.media_ref)
    WHERE dif.media_object_id = lp.media_object_id AND di.work_id = wf.work_id
    ORDER BY wp.id LIMIT 1), 0) AS INTEGER) AS part_id
FROM library_path lp JOIN work_file wf ON wf.media_object_id = lp.media_object_id
WHERE lp.root_folder_id = ? AND lp.rel_path = ?
ORDER BY wf.work_id LIMIT 1;

-- name: ResolvePlaybackWorkByExternalID :one
SELECT work_id FROM work_external_id WHERE provider = ? AND external_id = ?;

-- name: ResolvePlaybackPartByExternalID :one
SELECT wp.work_id, wp.id AS part_id FROM work_part_external_id wpe JOIN work_part wp ON wp.id = wpe.part_id
WHERE wpe.provider = ? AND wpe.external_id = ? ORDER BY wp.id LIMIT 1;

-- Rows of a paired instance are kept under its id negated, and are never told on.
-- name: ListWatchedWorkIDs :many
SELECT DISTINCT p.work_id FROM playback_state p
WHERE p.server_id > 0 AND p.work_id > sqlc.arg(after) AND p.updated_at >= sqlc.arg(since)
  AND EXISTS (SELECT 1 FROM desired_item d WHERE d.work_id = p.work_id AND d.category_id = sqlc.arg(category_id))
ORDER BY p.work_id LIMIT sqlc.arg(page);

-- name: ListWatchRowsOfWorks :many
SELECT p.server_id, p.server_user_id, p.work_id, CAST(COALESCE(wp.media_ref, '') AS TEXT) AS media_ref,
  p.played, p.play_count, p.position_ms, p.duration_ms, p.last_played_at, p.updated_at
FROM playback_state p LEFT JOIN work_part wp ON wp.id = p.part_id
WHERE p.server_id > 0 AND p.work_id IN (SELECT value FROM json_each(sqlc.arg(ids)));

-- name: GetWorkPartByRef :one
SELECT id FROM work_part WHERE work_id = ? AND media_ref = ? ORDER BY id LIMIT 1;
