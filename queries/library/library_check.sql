-- name: GetLibraryCheck :one
SELECT category_id, checked_at, result FROM library_check WHERE category_id = ?;

-- name: SaveLibraryCheck :exec
INSERT INTO library_check (category_id, checked_at, result) VALUES (?, ?, ?)
ON CONFLICT (category_id) DO UPDATE SET checked_at = excluded.checked_at, result = excluded.result;
