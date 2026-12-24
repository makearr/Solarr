-- Who recycled what. Column lists follow table order.

-- name: AddRecycleActor :exec
INSERT INTO recycle_actor (recycle_id, actor) VALUES (?, ?);

-- The same window as ListActiveRecycleBinNewestFirst.
-- name: ListRecycleActors :many
SELECT a.recycle_id, a.actor FROM recycle_bin r JOIN recycle_actor a ON a.recycle_id = r.id
WHERE r.restored_at IS NULL ORDER BY r.recycled_at DESC, r.id DESC LIMIT ?;
