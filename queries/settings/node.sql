-- The machines that take delegable work.

-- name: ListNodes :many
SELECT id, instance_id, name, builtin, state, paused, priority, priorities_json, max_parallel, groups_json, lanes_json,
  allow_transfer, version, hardware_json, last_seen_at, created_at, key_id, problem, tools_json
FROM node ORDER BY builtin DESC, name COLLATE NOCASE, id;

-- name: InsertBuiltinNode :exec
INSERT INTO node (instance_id, name, builtin, state, max_parallel, groups_json, lanes_json, created_at)
VALUES (?, ?, 1, 'enabled', 0, ?, '{}', ?)
ON CONFLICT (instance_id) DO NOTHING;

-- name: InsertNode :exec
INSERT INTO node (instance_id, name, builtin, state, priority, max_parallel, groups_json, lanes_json, version,
  hardware_json, last_seen_at, created_at, key_id, problem, tools_json)
VALUES (?, ?, 0, 'pending', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: UpdateNodeRegistration :exec
UPDATE node SET version = ?, hardware_json = ?, tools_json = ?, key_id = ?, state = ?, problem = ?, last_seen_at = ?
WHERE id = ? AND builtin = 0;

-- name: UpdateNodeSettings :exec
UPDATE node SET name = ?, priority = ?, priorities_json = ?, max_parallel = ?, groups_json = ?, lanes_json = ?,
  allow_transfer = ?
WHERE id = ?;

-- name: SetNodeState :exec
UPDATE node SET state = ?, problem = NULL WHERE id = ? AND builtin = 0;

-- name: SetNodePaused :exec
UPDATE node SET paused = ? WHERE id = ?;

-- name: SetNodeSeen :exec
UPDATE node SET last_seen_at = ? WHERE id = ?;

-- name: DeleteNode :execrows
DELETE FROM node WHERE id = ? AND builtin = 0;

-- name: ListNodePaths :many
SELECT node_id, root_folder_id, path, source, state, writable, verified, local, checked_at
FROM node_path ORDER BY node_id, root_folder_id;

-- name: SaveDetectedNodePath :exec
INSERT INTO node_path (node_id, root_folder_id, path, source, state, writable, verified, local, checked_at)
VALUES (?, ?, ?, 'auto', ?, ?, ?, ?, ?)
ON CONFLICT (node_id, root_folder_id) DO UPDATE SET path = excluded.path, state = excluded.state,
  writable = excluded.writable, verified = excluded.verified, local = excluded.local, checked_at = excluded.checked_at
WHERE node_path.source = 'auto';

-- name: CheckManualNodePath :exec
UPDATE node_path SET writable = ?, verified = ?, local = ?, checked_at = ?
WHERE node_id = ? AND root_folder_id = ? AND source = 'manual' AND path = ?;

-- name: SetManualNodePath :exec
INSERT INTO node_path (node_id, root_folder_id, path, source, state, writable)
VALUES (?, ?, ?, 'manual', ?, ?)
ON CONFLICT (node_id, root_folder_id) DO UPDATE SET path = excluded.path, source = 'manual', state = excluded.state,
  writable = excluded.writable, verified = 0, local = 0, checked_at = NULL;

-- name: DeleteNodePath :exec
DELETE FROM node_path WHERE node_id = ? AND root_folder_id = ?;
