-- Works the library check was told to leave where they are.

-- name: KeepWork :exec
INSERT OR IGNORE INTO check_kept (work_id, kept_at) VALUES (?, ?);

-- name: ListKeptWorkIDs :many
SELECT work_id FROM check_kept ORDER BY work_id;
