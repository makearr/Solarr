-- The statistics sources of an item's timeline: every one is read by an index, newest first, below a cursor.

-- name: ListTimelineDecisions :many
SELECT cd.id, cd.desired_item_id, cd.decided_at, cd.outcome, cd.rejections_json, cd.deferrals_json, c.title
FROM candidate_decision cd
JOIN candidate c ON c.id = cd.candidate_id
WHERE cd.desired_item_id IN (SELECT value FROM json_each(sqlc.arg(items)))
  AND cd.decided_at <= sqlc.arg(before_at) AND (cd.decided_at < sqlc.arg(before_at) OR cd.id < sqlc.arg(before_id))
ORDER BY cd.decided_at DESC, cd.id DESC LIMIT sqlc.arg(page_size);

-- name: ListTimelineHistory :many
SELECT id, at, kind, category_id, release_title, indexer, client, detail FROM history
WHERE work_id = sqlc.arg(work_id)
  AND at <= sqlc.arg(before_at) AND (at < sqlc.arg(before_at) OR id < sqlc.arg(before_id))
ORDER BY at DESC, id DESC LIMIT sqlc.arg(page_size);
