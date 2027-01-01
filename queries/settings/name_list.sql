-- name: ListNameLists :many
SELECT id, name, purpose, kind, location, format, category_id, enabled, refresh_hours, etag, checked_at, loaded_at, entries, report_json
FROM name_list ORDER BY name COLLATE NOCASE, id;

-- name: GetNameList :one
SELECT id, name, purpose, kind, location, format, category_id, enabled, refresh_hours, etag, checked_at, loaded_at, entries, report_json
FROM name_list WHERE id = ?;

-- name: CreateNameList :one
INSERT INTO name_list (name, purpose, kind, location, format, category_id, enabled, refresh_hours)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)
RETURNING id, name, purpose, kind, location, format, category_id, enabled, refresh_hours, etag, checked_at, loaded_at, entries, report_json;

-- A changed source forgets what was read from the old one.
-- name: UpdateNameList :execrows
UPDATE name_list SET name = ?, kind = ?, location = ?, format = ?, category_id = ?, enabled = ?, refresh_hours = ?,
  etag = '', checked_at = 0
WHERE id = ?;

-- name: SetNameListState :exec
UPDATE name_list SET etag = ?, checked_at = ?, loaded_at = ?, entries = ?, report_json = ? WHERE id = ?;

-- name: DeleteNameList :execrows
DELETE FROM name_list WHERE id = ?;

-- The entries that judge, in precedence: a person's own, then an added list's, then the shipped one's.
-- name: ListBlockEntries :many
SELECT e.id, e.list_id, l.name AS list_name, l.kind AS list_kind, e.media_type, e.match_kind, e.value, e.value_key, e.name, e.category,
  e.note, e.origin, e.licence, e.allow
FROM block_entry e JOIN name_list l ON l.id = e.list_id
WHERE l.enabled = 1
ORDER BY CASE l.kind WHEN 'own' THEN 0 WHEN 'default' THEN 2 ELSE 1 END, l.id, e.id;

-- name: CreateBlockEntry :one
INSERT INTO block_entry (list_id, media_type, match_kind, value, value_key, name, category, note, origin, licence, allow)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
RETURNING id;

-- name: UpdateBlockEntry :execrows
UPDATE block_entry SET media_type = ?, match_kind = ?, value = ?, value_key = ?, name = ?, category = ?, note = ?, allow = ?
WHERE id = ? AND list_id = ?;

-- name: DeleteBlockEntry :execrows
DELETE FROM block_entry WHERE id = ? AND list_id = ?;

-- name: DeleteBlockEntries :exec
DELETE FROM block_entry WHERE list_id = ?;

-- name: CountBlockEntries :one
SELECT CAST(COUNT(*) AS INTEGER) FROM block_entry WHERE list_id = ?;

-- name: FindBlockEntry :one
SELECT id FROM block_entry WHERE list_id = ? AND value_key = ? AND match_kind = ? AND media_type = ? LIMIT 1;
