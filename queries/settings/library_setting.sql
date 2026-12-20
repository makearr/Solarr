-- name: ListLibrarySettings :many
SELECT category_id, key, value_json FROM library_setting ORDER BY category_id, key;

-- name: UpsertLibrarySetting :exec
INSERT INTO library_setting (category_id, key, value_json) VALUES (?, ?, ?)
ON CONFLICT (category_id, key) DO UPDATE SET value_json = excluded.value_json;

-- name: DeleteLibrarySetting :exec
DELETE FROM library_setting WHERE category_id = ? AND key = ?;
