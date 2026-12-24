-- The machines that take delegable work.

-- name: ListNodes :many
SELECT id, instance_id, name, builtin, state, paused, priority, priorities_json, max_parallel, groups_json, lanes_json,
  allow_transfer, version, hardware_json, last_seen_at, created_at
FROM node ORDER BY builtin DESC, name COLLATE NOCASE, id;

-- name: InsertBuiltinNode :exec
INSERT INTO node (instance_id, name, builtin, state, max_parallel, groups_json, lanes_json, created_at)
VALUES (?, ?, 1, 'enabled', 0, ?, '{}', ?)
ON CONFLICT (instance_id) DO NOTHING;
