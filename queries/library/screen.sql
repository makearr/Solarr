-- The studios named on the works of one media type, for telling that a file belongs to them by its name.
-- name: ListHeldStudioNames :many
SELECT DISTINCT o.name FROM organisation o
JOIN work_organisation wo ON wo.organisation_id = o.id
JOIN work w ON w.id = wo.work_id
WHERE w.media_type = ?
ORDER BY o.name;

-- One path per work held in a library, for screening what the work's files are named.
-- name: ListWorkPathsInCategory :many
SELECT f.work_id, CAST(MIN(lp.rel_path) AS TEXT) AS rel_path
FROM work_file f
JOIN live_library_path lp ON lp.media_object_id = f.media_object_id
WHERE f.work_id IN (SELECT d.work_id FROM desired_item d WHERE d.category_id = ?)
GROUP BY f.work_id
ORDER BY f.work_id;

-- Which of a root's files belong to a work a provider id names: a screen takes no ordinary word of their name for a claim.
-- name: ListIdentifiedPathsOnRoot :many
SELECT lp.rel_path FROM live_library_path lp
WHERE lp.root_folder_id = sqlc.arg(root_folder_id) AND lp.rel_path IN (SELECT value FROM json_each(sqlc.arg(rel_paths)))
  AND EXISTS (SELECT 1 FROM work_file f JOIN work_external_id x ON x.work_id = f.work_id
              WHERE f.media_object_id = lp.media_object_id AND x.provider NOT LIKE 'local:%');
