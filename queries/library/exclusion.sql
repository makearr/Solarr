-- name: AddWorkExclusion :exec
INSERT INTO work_exclusion (media_type, provider, external_id, title, created_at) VALUES (?, ?, ?, ?, ?)
ON CONFLICT (provider, external_id) DO UPDATE SET title = excluded.title, media_type = excluded.media_type;

-- name: DeleteWorkExclusion :exec
DELETE FROM work_exclusion WHERE provider = ? AND external_id = ?;

-- name: ListWorkExclusions :many
SELECT media_type, provider, external_id, title, created_at FROM work_exclusion
WHERE media_type = ? ORDER BY title COLLATE NOCASE, provider, external_id;

-- One row per removal (the ids of one removed work share title and moment), read in pages.
-- name: ListWorkExclusionRemovals :many
SELECT title, created_at, CAST(MIN(provider || char(31) || external_id) AS TEXT) AS first_id
FROM work_exclusion
WHERE media_type = sqlc.arg(media_type)
  AND (title COLLATE NOCASE > sqlc.arg(after_title) OR (title COLLATE NOCASE = sqlc.arg(after_title)
       AND (title > sqlc.arg(after_title) OR (title = sqlc.arg(after_title) AND created_at > sqlc.arg(after_at)))))
GROUP BY title, created_at
ORDER BY title COLLATE NOCASE, title, created_at
LIMIT sqlc.arg(row_limit);

-- name: CountWorkExclusionRemovals :one
SELECT CAST(COUNT(*) AS INTEGER) AS removals
FROM (SELECT 1 FROM work_exclusion WHERE media_type = ? GROUP BY title, created_at LIMIT 10000);

-- Which of several external ids carry an exclusion, for ids given as a JSON array; the caller matches the provider.
-- name: ListWorkExclusionsOfIDs :many
SELECT provider, external_id FROM work_exclusion WHERE external_id IN (SELECT value FROM json_each(sqlc.arg(ids)));

-- name: CountWorkExclusion :one
SELECT CAST(COUNT(*) AS INTEGER) AS excluded FROM work_exclusion WHERE provider = ? AND external_id = ?;
