-- Works the library check was told to leave where they are.

-- name: KeepWork :exec
INSERT OR IGNORE INTO check_kept (work_id, kept_at) VALUES (?, ?);

-- name: ListKeptWorkIDs :many
SELECT work_id FROM check_kept ORDER BY work_id;

-- name: ForgetKeptWork :exec
DELETE FROM check_kept WHERE work_id = ?;

-- The decisions for works held or wanted in any of the categories, newest first.
-- name: ListKeptWorksOfCategories :many
SELECT k.work_id, w.canonical_title, w.media_type, k.kept_at,
       CAST((SELECT MIN(d.category_id) FROM desired_item d WHERE d.work_id = k.work_id
             AND d.category_id IN (SELECT value FROM json_each(sqlc.arg(category_ids)))) AS INTEGER) AS category_id
FROM check_kept k
JOIN work w ON w.id = k.work_id
WHERE EXISTS (SELECT 1 FROM desired_item d WHERE d.work_id = k.work_id
              AND d.category_id IN (SELECT value FROM json_each(sqlc.arg(category_ids))))
  AND (k.kept_at < sqlc.arg(before_at) OR (k.kept_at = sqlc.arg(before_at) AND k.work_id < sqlc.arg(before_id)))
ORDER BY k.kept_at DESC, k.work_id DESC
LIMIT sqlc.arg(page_size);
