-- The studios named on the works of one media type, for telling that a file belongs to them by its name.
-- name: ListHeldStudioNames :many
SELECT DISTINCT o.name FROM organisation o
JOIN work_organisation wo ON wo.organisation_id = o.id
JOIN work w ON w.id = wo.work_id
WHERE w.media_type = ?
ORDER BY o.name;

-- The people credited on the works of one media type.
-- name: ListHeldCreditedNames :many
SELECT DISTINCT p.name FROM person p
JOIN credit c ON c.person_id = p.id
JOIN work w ON w.id = c.work_id
WHERE w.media_type = ?
ORDER BY p.name;

-- One path per work held in a library, for screening what the work's files are named.
-- name: ListWorkPathsInCategory :many
SELECT f.work_id, CAST(MIN(lp.rel_path) AS TEXT) AS rel_path
FROM work_file f
JOIN live_library_path lp ON lp.media_object_id = f.media_object_id
WHERE f.work_id IN (SELECT d.work_id FROM desired_item d WHERE d.category_id = ?)
GROUP BY f.work_id
ORDER BY f.work_id;
