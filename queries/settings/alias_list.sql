-- name: ListAliasLists :many
SELECT id, name, kind, location, format, category_id, enabled, refresh_hours, etag, checked_at, loaded_at, entries, report_json
FROM alias_list ORDER BY name COLLATE NOCASE, id;

-- name: GetAliasList :one
SELECT id, name, kind, location, format, category_id, enabled, refresh_hours, etag, checked_at, loaded_at, entries, report_json
FROM alias_list WHERE id = ?;

-- name: CreateAliasList :one
INSERT INTO alias_list (name, kind, location, format, category_id, enabled, refresh_hours)
VALUES (?, ?, ?, ?, ?, ?, ?)
RETURNING id, name, kind, location, format, category_id, enabled, refresh_hours, etag, checked_at, loaded_at, entries, report_json;

-- A changed source forgets what was read from the old one.
-- name: UpdateAliasList :execrows
UPDATE alias_list SET name = ?, kind = ?, location = ?, format = ?, category_id = ?, enabled = ?, refresh_hours = ?,
  etag = '', checked_at = 0
WHERE id = ?;

-- name: SetAliasListState :exec
UPDATE alias_list SET etag = ?, checked_at = ?, loaded_at = ?, entries = ?, report_json = ? WHERE id = ?;

-- name: DeleteAliasList :execrows
DELETE FROM alias_list WHERE id = ?;
