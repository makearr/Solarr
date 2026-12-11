-- name: ListCategories :many
SELECT id, media_type, name, priority_rank, quality_profile_id, language_profile_id,
       monitor_discovered, naming_profile_id, monitor_release_types, quality_cutoff_profile_id, quality_upgrades,
       preferred_protocol, protocol_delay_minutes, tv_monitor, kind, search_share, max_age, allow_unrated, library_id, rules_json, search_split_new, search_split_gap, search_split_upgrade, search_split_default
FROM category ORDER BY priority_rank, name;

-- name: GetCategory :one
SELECT id, media_type, name, priority_rank, quality_profile_id, language_profile_id,
       monitor_discovered, naming_profile_id, monitor_release_types, quality_cutoff_profile_id, quality_upgrades,
       preferred_protocol, protocol_delay_minutes, tv_monitor, kind, search_share, max_age, allow_unrated, library_id, rules_json, search_split_new, search_split_gap, search_split_upgrade, search_split_default
FROM category WHERE id = ?;

-- name: CreateCategory :one
INSERT INTO category (media_type, name, priority_rank, kind)
VALUES (?, ?, ?, ?)
RETURNING id, media_type, name, priority_rank, quality_profile_id, language_profile_id,
          monitor_discovered, naming_profile_id, monitor_release_types, quality_cutoff_profile_id, quality_upgrades,
       preferred_protocol, protocol_delay_minutes, tv_monitor, kind, search_share, max_age, allow_unrated, library_id, rules_json, search_split_new, search_split_gap, search_split_upgrade, search_split_default;

-- name: SetCategorySearch :exec
UPDATE category SET search_share = ?, search_split_new = ?, search_split_gap = ?, search_split_upgrade = ?, search_split_default = ? WHERE id = ?;

-- name: UpdateCategory :exec
UPDATE category SET name = ?, priority_rank = ? WHERE id = ?;

-- name: SetCategoryMonitorDiscovered :exec
UPDATE category SET monitor_discovered = ? WHERE id = ?;

-- name: SetCategoryKind :exec
UPDATE category SET kind = ? WHERE id = ?;

-- name: SetCategoryRules :exec
UPDATE category SET rules_json = ? WHERE id = ?;

-- name: SetCategoryLibrary :exec
UPDATE category SET library_id = ? WHERE id = ?;

-- What a library's members keep equal to it: name, priority, rating limit and search share.
-- name: SyncLibraryMembers :exec
UPDATE category SET
  name          = (SELECT p.name FROM category p WHERE p.id = sqlc.arg(head_id)),
  priority_rank = (SELECT p.priority_rank FROM category p WHERE p.id = sqlc.arg(head_id)),
  max_age       = (SELECT p.max_age FROM category p WHERE p.id = sqlc.arg(head_id)),
  allow_unrated = (SELECT p.allow_unrated FROM category p WHERE p.id = sqlc.arg(head_id)),
  search_share         = (SELECT p.search_share FROM category p WHERE p.id = sqlc.arg(head_id)),
  search_split_new     = (SELECT p.search_split_new FROM category p WHERE p.id = sqlc.arg(head_id)),
  search_split_gap     = (SELECT p.search_split_gap FROM category p WHERE p.id = sqlc.arg(head_id)),
  search_split_upgrade = (SELECT p.search_split_upgrade FROM category p WHERE p.id = sqlc.arg(head_id)),
  search_split_default = (SELECT p.search_split_default FROM category p WHERE p.id = sqlc.arg(head_id))
WHERE category.library_id = sqlc.arg(head_id);

-- name: SetCategoryRank :exec
UPDATE category SET priority_rank = ? WHERE id = ?;

-- name: SetCategoryRatingLimit :exec
UPDATE category SET max_age = ?, allow_unrated = ? WHERE id = ?;

-- name: SetCategoryTVMonitor :exec
UPDATE category SET tv_monitor = ? WHERE id = ?;

-- name: SetCategoryMonitorReleaseTypes :exec
UPDATE category SET monitor_release_types = ? WHERE id = ?;

-- name: DeleteCategory :exec
DELETE FROM category WHERE id = ?;

-- name: ListRootFolders :many
SELECT id, path, label, online, writable, writable_reason, read_only, allow_rename,
       total_bytes, free_bytes, min_free_bytes, capacity_checked_at, fs_id, capabilities_json,
       drain_state, drain_job_id, offline_auto, offline_reason, seen_entries, min_free_percent, library_bytes
FROM root_folder ORDER BY path;

-- name: CreateRootFolder :one
INSERT INTO root_folder (path, label, online, min_free_bytes)
VALUES (?, ?, ?, ?)
RETURNING id, path, label, online, writable, writable_reason, read_only, allow_rename,
          total_bytes, free_bytes, min_free_bytes, capacity_checked_at, fs_id, capabilities_json,
       drain_state, drain_job_id, offline_auto, offline_reason, seen_entries, min_free_percent, library_bytes;

-- name: SetRootFolderOnline :exec
-- A person's declaration: never Solarr's own, and the emptiness it accepts is the new normal.
UPDATE root_folder SET online = ?, offline_auto = 0, offline_reason = NULL, seen_entries = 0 WHERE id = ?;

-- name: SetRootFolderReachability :exec
UPDATE root_folder SET online = ?, offline_auto = ?, offline_reason = ?, seen_entries = ? WHERE id = ?;

-- name: SetRootFolderPolicy :exec
-- read_only and allow_rename are the user's own policy (section 11.7,
-- Invariant 69); min_free_bytes is their reserve. Kept separate from
-- SetRootFolderCapacity below, which only the capacity job ever calls.
UPDATE root_folder SET read_only = ?, allow_rename = ?, min_free_bytes = ?, min_free_percent = ? WHERE id = ?;

-- name: SetRootFolderCapacity :exec
-- The capacity-polling job's own write: everything it probes, in one
-- statement, so a root's reading is never partially updated.
UPDATE root_folder
SET writable = ?, writable_reason = ?, total_bytes = ?, free_bytes = ?,
    capacity_checked_at = ?, fs_id = ?, capabilities_json = ?, library_bytes = ?
WHERE id = ?;

-- name: SetRootFolderDrainState :exec
-- ADR-51's own drain state machine; drain_job_id is library.db's own id
-- (no FK, cross-db), null once a drain finishes or is cancelled.
UPDATE root_folder SET drain_state = ?, drain_job_id = ? WHERE id = ?;

-- name: DeleteRootFolder :exec
DELETE FROM root_folder WHERE id = ?;

-- name: DeletePlacementAffinityOfRootFolder :exec
DELETE FROM placement_affinity WHERE root_folder_id = ?;

-- name: GetPlacementAffinity :one
SELECT root_folder_id FROM placement_affinity WHERE category_id = ? AND affinity_key = ?;

-- name: SetPlacementAffinity :exec
INSERT INTO placement_affinity (category_id, affinity_key, root_folder_id, updated_at)
VALUES (?, ?, ?, ?)
ON CONFLICT (category_id, affinity_key) DO UPDATE
  SET root_folder_id = excluded.root_folder_id, updated_at = excluded.updated_at;

-- name: ListCategoryRootFolders :many
SELECT category_id, root_folder_id, ord, weight, accepts_new
FROM category_root_folder ORDER BY category_id, ord;

-- name: AttachRootFolderToCategory :exec
INSERT INTO category_root_folder (category_id, root_folder_id, ord, weight, accepts_new)
VALUES (?, ?, ?, ?, ?)
ON CONFLICT (category_id, root_folder_id) DO UPDATE
  SET ord = excluded.ord, weight = excluded.weight, accepts_new = excluded.accepts_new;

-- name: DetachRootFolderFromCategory :exec
DELETE FROM category_root_folder WHERE category_id = ? AND root_folder_id = ?;

-- Invariant 41: deleting an entity in use is refused with a count of what
-- references it, so the user gets a reason rather than a constraint violation.

-- name: CountCategoriesUsingRootFolder :one
SELECT count(*) FROM category_root_folder WHERE root_folder_id = ?;

-- name: CountRootFoldersInCategory :one
SELECT count(*) FROM category_root_folder WHERE category_id = ?;

-- name: CountUsersWithCategoryAccess :one
SELECT count(*) FROM user_category_access WHERE category_id = ?;
