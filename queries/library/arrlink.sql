-- name: UpsertArrLink :exec
INSERT INTO arr_link (instance_id, source_kind, source_id, local_kind, local_id) VALUES (?, ?, ?, ?, ?)
ON CONFLICT (instance_id, source_kind, source_id) DO UPDATE SET local_kind = excluded.local_kind, local_id = excluded.local_id;

-- A merge deletes the row the link names; the *Arr item is what took its place.
-- name: MoveArrLinks :exec
UPDATE arr_link SET local_id = sqlc.arg(to_id) WHERE local_kind = sqlc.arg(local_kind) AND local_id = sqlc.arg(from_id);

-- name: SetArrLinkSynced :exec
UPDATE arr_link SET synced_monitored = ? WHERE instance_id = ? AND source_kind = ? AND source_id = ?;

-- name: ListArrLinksForInstance :many
SELECT source_kind, source_id, local_kind, local_id, synced_monitored, followed_at FROM arr_link WHERE instance_id = ? ORDER BY source_kind, source_id;

-- name: DeleteArrLinksForInstance :exec
DELETE FROM arr_link WHERE instance_id = ?;

-- name: SetArrLinkWatched :exec
UPDATE arr_link SET synced_monitored = ?, followed_at = ? WHERE instance_id = ? AND source_kind = ? AND source_id = ?;

-- A reverted import takes its follows along; a link left behind would read that as a person unfollowing.
-- name: DeleteArrSubjectLinksForInstance :exec
DELETE FROM arr_link WHERE instance_id = ? AND local_kind <> 'work';

-- The newest enabled follow a people sync did not make; 0: none.
-- name: NewestOwnFollow :one
SELECT CAST(COALESCE(MAX(s.created_at), 0) AS INTEGER) AS newest FROM subscription s
WHERE s.subject_type = sqlc.arg(subject_type) AND s.subject_id = sqlc.arg(subject_id) AND s.enabled = 1
  AND NOT (s.user_id IS NULL AND EXISTS (SELECT 1 FROM arr_link l
           WHERE l.local_kind = s.subject_type AND l.local_id = s.subject_id AND l.followed_at = s.created_at));

-- name: CountArrLinksWatching :one
SELECT CAST(COUNT(*) AS INTEGER) AS watching FROM arr_link
WHERE local_kind = ? AND local_id = ? AND instance_id <> ? AND synced_monitored = 1;
