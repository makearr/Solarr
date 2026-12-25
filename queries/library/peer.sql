-- What the library keeps about paired instances.

-- name: DeletePeerWorks :execrows
DELETE FROM peer_work WHERE (peer_id, peer_work_id) IN
  (SELECT p.peer_id, p.peer_work_id FROM peer_work p WHERE p.peer_id = sqlc.arg(peer_id) ORDER BY p.peer_work_id LIMIT sqlc.arg(page));
