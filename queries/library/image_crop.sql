-- The crop of a picture, by its address.

-- name: GetImageCrop :one
SELECT address, x, y, width, height, updated_at FROM image_crop WHERE address = ?;

-- name: SetImageCrop :exec
INSERT INTO image_crop (address, x, y, width, height, updated_at) VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT (address) DO UPDATE SET x = excluded.x, y = excluded.y, width = excluded.width, height = excluded.height, updated_at = excluded.updated_at;

-- name: DeleteImageCrop :exec
DELETE FROM image_crop WHERE address = ?;

-- Every picture that has had a crop, even one removed again (width 0): the version its address, and the work or person copies made from it, are asked for under.
-- name: ListImageCropVersions :many
SELECT c.address, c.updated_at, COALESCE(a.subject_type, '') AS subject_type, CAST(COALESCE(a.subject_id, 0) AS INTEGER) AS subject_id
FROM image_crop c LEFT JOIN artwork a ON a.source_url = c.address AND a.cache_key <> ''
ORDER BY c.address, a.subject_type, a.subject_id;
