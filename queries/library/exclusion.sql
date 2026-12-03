-- name: AddWorkExclusion :exec
INSERT INTO work_exclusion (media_type, provider, external_id, title, created_at) VALUES (?, ?, ?, ?, ?)
ON CONFLICT (provider, external_id) DO UPDATE SET title = excluded.title, media_type = excluded.media_type;

-- name: DeleteWorkExclusion :exec
DELETE FROM work_exclusion WHERE provider = ? AND external_id = ?;

-- name: ListWorkExclusions :many
SELECT media_type, provider, external_id, title, created_at FROM work_exclusion
WHERE media_type = ? ORDER BY title COLLATE NOCASE, provider, external_id;

-- Which of several external ids carry an exclusion, for ids given as a JSON array; the caller matches the provider.
-- name: ListWorkExclusionsOfIDs :many
SELECT provider, external_id FROM work_exclusion WHERE external_id IN (SELECT value FROM json_each(sqlc.arg(ids)));

-- name: CountWorkExclusion :one
SELECT CAST(COUNT(*) AS INTEGER) AS excluded FROM work_exclusion WHERE provider = ? AND external_id = ?;
