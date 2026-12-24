-- Searches of a wanted item and the sources of an item's timeline: every one is read by an index, newest first, below a cursor.

-- name: InsertItemSearch :exec
INSERT INTO item_search (desired_item_id, at, result, refusal, releases) VALUES (?, ?, ?, ?, ?);

-- name: PruneItemSearches :exec
DELETE FROM item_search
WHERE item_search.desired_item_id = sqlc.arg(desired_item_id)
  AND item_search.id NOT IN (
    SELECT newest.id FROM item_search AS newest WHERE newest.desired_item_id = sqlc.arg(desired_item_id)
    ORDER BY newest.at DESC, newest.id DESC LIMIT sqlc.arg(keep));

-- name: ListTimelineItems :many
SELECT id, category_id FROM desired_item WHERE work_id = ? ORDER BY id;

-- name: ListTimelineSearches :many
SELECT s.id, s.desired_item_id, s.at, s.result, s.refusal, s.releases FROM item_search s
WHERE s.desired_item_id IN (SELECT value FROM json_each(sqlc.arg(items)))
  AND s.at <= sqlc.arg(before_at) AND (s.at < sqlc.arg(before_at) OR s.id < sqlc.arg(before_id))
ORDER BY s.at DESC, s.id DESC LIMIT sqlc.arg(page_size);

-- name: ListTimelineImportChecks :many
SELECT d.id, d.desired_item_id, d.decided_at, d.outcome, d.reason_json FROM import_decision d
WHERE d.desired_item_id IN (SELECT value FROM json_each(sqlc.arg(items)))
  AND d.decided_at <= sqlc.arg(before_at) AND (d.decided_at < sqlc.arg(before_at) OR d.id < sqlc.arg(before_id))
ORDER BY d.decided_at DESC, d.id DESC LIMIT sqlc.arg(page_size);

-- name: ListTimelineBlocks :many
SELECT b.id, b.desired_item_id, b.created_at, b.reason, b.detail_json, b.title FROM blocklisted_release b
WHERE b.desired_item_id IN (SELECT value FROM json_each(sqlc.arg(items)))
  AND b.created_at <= sqlc.arg(before_at) AND (b.created_at < sqlc.arg(before_at) OR b.id < sqlc.arg(before_id))
ORDER BY b.created_at DESC, b.id DESC LIMIT sqlc.arg(page_size);

-- name: ListTimelineDownloads :many
SELECT a.id, a.desired_item_id, a.updated_at, a.state, a.last_error, a.candidate_title FROM acquisition a
WHERE a.desired_item_id IN (SELECT value FROM json_each(sqlc.arg(items)))
  AND a.updated_at <= sqlc.arg(before_at) AND (a.updated_at < sqlc.arg(before_at) OR a.id < sqlc.arg(before_id))
ORDER BY a.updated_at DESC, a.id DESC LIMIT sqlc.arg(page_size);

-- name: ListTimelineRequests :many
SELECT r.id, r.created_at, r.state, r.category_id FROM request r
WHERE r.work_id = sqlc.arg(work_id)
  AND r.created_at <= sqlc.arg(before_at) AND (r.created_at < sqlc.arg(before_at) OR r.id < sqlc.arg(before_id))
ORDER BY r.created_at DESC, r.id DESC LIMIT sqlc.arg(page_size);

-- name: GetTimelineAdded :one
SELECT added_at FROM work WHERE id = ?;
