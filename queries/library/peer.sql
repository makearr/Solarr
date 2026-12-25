-- What the library keeps about paired instances.

-- name: DeletePeerWorks :execrows
DELETE FROM peer_work WHERE (peer_id, peer_work_id) IN
  (SELECT p.peer_id, p.peer_work_id FROM peer_work p WHERE p.peer_id = sqlc.arg(peer_id) ORDER BY p.peer_work_id LIMIT sqlc.arg(page));

-- name: ListLibraryWorkIDs :many
SELECT DISTINCT work_id FROM desired_item WHERE category_id = sqlc.arg(category_id) ORDER BY work_id;

-- name: CountLibraryWorks :one
SELECT CAST(COUNT(DISTINCT work_id) AS INTEGER) AS total FROM desired_item WHERE category_id = sqlc.arg(category_id);

-- name: ListLibrariesOfWorks :many
SELECT DISTINCT work_id, category_id FROM desired_item WHERE work_id IN (SELECT value FROM json_each(sqlc.arg(work_ids)));
