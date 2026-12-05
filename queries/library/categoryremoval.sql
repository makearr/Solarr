-- The works a library ends: the ones it wants and the ones filed under its own root folders.
-- name: ListRemovalWorkIDs :many
SELECT CAST(work_id AS INTEGER) AS work_id FROM (
  SELECT work_id FROM desired_item WHERE category_id = sqlc.arg(category_id)
  UNION
  SELECT work_id FROM work_root_folder WHERE root_folder_id IN (SELECT value FROM json_each(sqlc.arg(root_ids)))
) ORDER BY work_id;

-- name: DropWantedItemsOfWorks :exec
DELETE FROM desired_item WHERE category_id = sqlc.arg(category_id) AND work_id IN (SELECT value FROM json_each(sqlc.arg(work_ids)));

-- name: DropRootLinksOfWorks :exec
DELETE FROM work_root_folder
WHERE work_id IN (SELECT value FROM json_each(sqlc.arg(work_ids))) AND root_folder_id IN (SELECT value FROM json_each(sqlc.arg(root_ids)));

-- name: ListFilePathsOfWorksOnRoots :many
SELECT lp.id, lp.media_object_id FROM library_path lp
WHERE lp.root_folder_id IN (SELECT value FROM json_each(sqlc.arg(root_ids)))
  AND lp.media_object_id IN (SELECT wf.media_object_id FROM work_file wf WHERE wf.work_id IN (SELECT value FROM json_each(sqlc.arg(work_ids))));

-- name: NextLibraryPathsOnRoots :many
SELECT id, media_object_id FROM library_path
WHERE root_folder_id IN (SELECT value FROM json_each(sqlc.arg(root_ids))) AND id > sqlc.arg(after_id)
ORDER BY id LIMIT sqlc.arg(page_size);

-- name: ForgetPathsInAcquisitions :exec
UPDATE acquisition_file SET library_path_id = NULL WHERE library_path_id IN (SELECT value FROM json_each(sqlc.arg(path_ids)));

-- name: ForgetObjectsInAcquisitions :exec
UPDATE acquisition_file SET media_object_id = NULL
WHERE media_object_id IN (SELECT value FROM json_each(sqlc.arg(object_ids)))
  AND NOT EXISTS (SELECT 1 FROM library_path lp WHERE lp.media_object_id = acquisition_file.media_object_id);

-- name: DropLibraryPathsByID :exec
DELETE FROM library_path WHERE id IN (SELECT value FROM json_each(sqlc.arg(path_ids)));

-- name: DropUnpathedMediaObjects :exec
DELETE FROM media_object
WHERE id IN (SELECT value FROM json_each(sqlc.arg(object_ids)))
  AND NOT EXISTS (SELECT 1 FROM library_path lp WHERE lp.media_object_id = media_object.id);

-- name: ForgetWorksInImports :exec
UPDATE import_unit SET work_id = NULL WHERE work_id IN (SELECT value FROM json_each(sqlc.arg(work_ids)));

-- name: ForgetWorksInPackItems :exec
UPDATE pack_item SET work_id = NULL WHERE work_id IN (SELECT value FROM json_each(sqlc.arg(work_ids)));

-- A work still wanted, filed on a root folder or holding a file stays; the others are the library's own and go.
-- name: ListWorksWithoutPresence :many
SELECT w.id FROM work w
WHERE w.id IN (SELECT value FROM json_each(sqlc.arg(work_ids)))
  AND NOT EXISTS (SELECT 1 FROM desired_item d WHERE d.work_id = w.id)
  AND NOT EXISTS (SELECT 1 FROM work_root_folder r WHERE r.work_id = w.id)
  AND NOT EXISTS (SELECT 1 FROM work_file f WHERE f.work_id = w.id);

-- name: DropCategoryTranscodeItems :exec
DELETE FROM transcode_item WHERE category_id = ?;

-- name: DropCategoryMediaServerPending :exec
DELETE FROM media_server_pending WHERE category_id = ?;

-- name: ForgetCategoryInImportUnits :exec
UPDATE import_unit SET category_id = NULL WHERE category_id = ?;

-- Every library id the library file still names: what a removed library leaves behind.
-- name: ListNamedCategoryIDs :many
SELECT CAST(category_id AS INTEGER) AS category_id FROM (
  SELECT category_id FROM desired_item UNION SELECT category_id FROM person_library UNION SELECT category_id FROM organisation_library
  UNION SELECT category_id FROM request UNION SELECT category_id FROM collection UNION SELECT category_id FROM import_session
  UNION SELECT category_id FROM move_job UNION SELECT category_id FROM "subscription" UNION SELECT category_id FROM transcode_item
  UNION SELECT category_id FROM media_server_pending UNION SELECT category_id FROM recommendation UNION SELECT category_id FROM recommendation_feed
  UNION SELECT category_id FROM recommendation_auto_add
) WHERE category_id IS NOT NULL AND category_id > 0 ORDER BY category_id;

-- name: DropCategoryCounters :exec
DELETE FROM counter WHERE scope = ?;
