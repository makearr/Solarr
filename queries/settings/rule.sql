-- Rules. Column lists follow table order.

-- name: ListRules :many
SELECT id, name, enabled, event, category_id, media_type, tag_id, reason, quality_profile_id, webhook_id, created_at FROM rule ORDER BY id;

-- name: InsertRule :one
INSERT INTO rule (name, enabled, event, category_id, media_type, tag_id, reason, quality_profile_id, webhook_id, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id;

-- name: UpdateRule :execrows
UPDATE rule SET name = ?, enabled = ?, event = ?, category_id = ?, media_type = ?, tag_id = ?, reason = ?, quality_profile_id = ?, webhook_id = ? WHERE id = ?;

-- name: DeleteRule :execrows
DELETE FROM rule WHERE id = ?;
