-- The instances this one is paired with.

-- name: ListPeers :many
SELECT id, instance_id, name, url, key_sealed, inbound_key_id, state, accepts_changes, ip_mode, share_metadata,
  share_facts, fetch_files, sync_watch, fetch_limit_kbps, created_at, local_name, answers_cursor, work_for, sync_users
FROM peer ORDER BY COALESCE(NULLIF(local_name, ''), name) COLLATE NOCASE, id;

-- name: GetPeer :one
SELECT id, instance_id, name, url, key_sealed, inbound_key_id, state, accepts_changes, ip_mode, share_metadata,
  share_facts, fetch_files, sync_watch, fetch_limit_kbps, created_at, local_name, answers_cursor, work_for, sync_users
FROM peer WHERE id = ?;

-- name: UpsertPeer :one
INSERT INTO peer (instance_id, name, url, key_sealed, inbound_key_id, state, accepts_changes, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (instance_id) DO UPDATE SET
  name = excluded.name, url = excluded.url, key_sealed = excluded.key_sealed, inbound_key_id = excluded.inbound_key_id,
  state = excluded.state, accepts_changes = excluded.accepts_changes
RETURNING id, instance_id, name, url, key_sealed, inbound_key_id, state, accepts_changes, ip_mode, share_metadata,
  share_facts, fetch_files, sync_watch, fetch_limit_kbps, created_at, local_name, answers_cursor, work_for, sync_users;

-- name: SetPeerState :exec
UPDATE peer SET state = ? WHERE id = ?;

-- name: SetPeerAnswersCursor :exec
UPDATE peer SET answers_cursor = ? WHERE id = ?;

-- name: SetPeerHello :exec
UPDATE peer SET name = ?, accepts_changes = ? WHERE id = ?;

-- name: UpdatePeerOptions :exec
UPDATE peer SET url = ?, ip_mode = ?, share_metadata = ?, share_facts = ?, fetch_files = ?, sync_watch = ?,
  fetch_limit_kbps = ?, local_name = ?, work_for = ?, sync_users = ?
WHERE id = ?;

-- name: DeletePeer :exec
DELETE FROM peer WHERE id = ?;

-- name: CountPeersOfKey :one
SELECT CAST(COUNT(*) AS INTEGER) AS peers FROM peer WHERE inbound_key_id = ?;

-- name: ListPeerPaths :many
SELECT peer_id, peer_root_id, peer_path, local_path, source, state, checked_at, confirmed
FROM peer_path WHERE peer_id = ? ORDER BY peer_path, peer_root_id;

-- name: SetPeerPath :exec
INSERT INTO peer_path (peer_id, peer_root_id, peer_path, local_path, source, state, checked_at, confirmed)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (peer_id, peer_root_id) DO UPDATE SET
  peer_path = excluded.peer_path, local_path = excluded.local_path, source = excluded.source, state = excluded.state,
  checked_at = excluded.checked_at, confirmed = excluded.confirmed;

-- name: ConfirmPeerPath :exec
UPDATE peer_path SET confirmed = ? WHERE peer_id = ? AND peer_root_id = ? AND source = 'manual';

-- name: DeletePeerPath :exec
DELETE FROM peer_path WHERE peer_id = ? AND peer_root_id = ?;

-- name: ListPeerLibraries :many
SELECT peer_id, category_id, peer_category_id, peer_name, direction, files, sync_removals, acquire, sync_watch, cursor, send_new, accept_new, keep_removals, cold, cold_next, cold_new_days, cold_watched_days, cold_limit_gb
FROM peer_library ORDER BY peer_id, category_id, peer_category_id;

-- name: SetPeerLibrary :exec
INSERT INTO peer_library (peer_id, category_id, peer_category_id, peer_name, direction, files, sync_removals, acquire, sync_watch, send_new, accept_new, keep_removals, cold, cold_next, cold_new_days, cold_watched_days, cold_limit_gb)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (peer_id, category_id, peer_category_id) DO UPDATE SET
  peer_name = excluded.peer_name, direction = excluded.direction, files = excluded.files,
  sync_removals = excluded.sync_removals, acquire = excluded.acquire, sync_watch = excluded.sync_watch,
  send_new = excluded.send_new, accept_new = excluded.accept_new, keep_removals = excluded.keep_removals,
  cold = excluded.cold, cold_next = excluded.cold_next, cold_new_days = excluded.cold_new_days,
  cold_watched_days = excluded.cold_watched_days, cold_limit_gb = excluded.cold_limit_gb;

-- name: SetPeerLibraryCursor :exec
UPDATE peer_library SET cursor = ? WHERE peer_id = ? AND category_id = ? AND peer_category_id = ?;

-- name: DeletePeerLibrary :exec
DELETE FROM peer_library WHERE peer_id = ? AND category_id = ? AND peer_category_id = ?;

-- name: ListPeerUsers :many
SELECT peer_id, peer_user_id, peer_username, user_id
FROM peer_user WHERE peer_id = ? ORDER BY peer_username COLLATE NOCASE, peer_user_id;

-- name: SetPeerUser :exec
INSERT INTO peer_user (peer_id, peer_user_id, peer_username, user_id)
VALUES (?, ?, ?, ?)
ON CONFLICT (peer_id, peer_user_id) DO UPDATE SET peer_username = excluded.peer_username, user_id = excluded.user_id;

-- name: GetSealedAPIKey :one
SELECT user_id, purpose, key_sealed FROM api_key WHERE id = ?;

-- name: ListPeerAccounts :many
SELECT peer_id, peer_user_id, user_id, created, their_hash, their_role, their_access, our_hash, our_role, our_access, offered_role
FROM peer_account WHERE peer_id = ? ORDER BY peer_user_id;

-- name: SetPeerAccount :exec
INSERT INTO peer_account (peer_id, peer_user_id, user_id, created, their_hash, their_role, their_access, our_hash, our_role, our_access, offered_role)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (peer_id, peer_user_id) DO UPDATE SET user_id = excluded.user_id, created = excluded.created,
  their_hash = excluded.their_hash, their_role = excluded.their_role, their_access = excluded.their_access,
  our_hash = excluded.our_hash, our_role = excluded.our_role, our_access = excluded.our_access, offered_role = excluded.offered_role;
