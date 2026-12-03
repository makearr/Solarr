-- The crop of a picture, by its address.

-- name: GetImageCrop :one
SELECT address, x, y, width, height, updated_at FROM image_crop WHERE address = ?;

-- name: SetImageCrop :exec
INSERT INTO image_crop (address, x, y, width, height, updated_at) VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT (address) DO UPDATE SET x = excluded.x, y = excluded.y, width = excluded.width, height = excluded.height, updated_at = excluded.updated_at;

-- name: DeleteImageCrop :exec
DELETE FROM image_crop WHERE address = ?;
