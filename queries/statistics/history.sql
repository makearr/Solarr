-- name: AppendHistory :one
INSERT INTO history (at, kind, category_id, work_id, acquisition_id, release_title, work_title, lead_name, indexer, client, detail, event_id)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
RETURNING id;

-- One page of history, newest first; with outcomes, without the grabs.
-- name: ListHistory :many
SELECT id, at, kind, category_id, work_id, acquisition_id, release_title, work_title, lead_name, indexer, client, detail, event_id
FROM history
WHERE id < sqlc.arg(before_id) AND (CAST(sqlc.arg(outcomes) AS INTEGER) = 0 OR kind <> 'download.grabbed')
ORDER BY id DESC
LIMIT sqlc.arg(page_size);

-- One page of one work's history, newest first: read from the index of its work, not by walking the whole history.
-- name: ListHistoryOfWork :many
SELECT id, at, kind, category_id, work_id, acquisition_id, release_title, work_title, lead_name, indexer, client, detail, event_id
FROM history
WHERE work_id = sqlc.arg(work_id) AND id < sqlc.arg(before_id)
ORDER BY +id DESC
LIMIT sqlc.arg(page_size);

-- name: MoveHistoryToWork :exec
UPDATE history SET work_id = sqlc.arg(to_work_id) WHERE work_id = sqlc.arg(from_work_id);

-- Grabs, imports and failures per library and indexer since a time; history keeps the indexer's name as it was then.
-- name: AggregateHistoryByIndexer :many
SELECT category_id, indexer, CAST(REPLACE(kind, 'download.', '') AS TEXT) AS kind, CAST(COUNT(*) AS INTEGER) AS events
FROM history
WHERE at >= sqlc.arg(since) AND indexer <> '' AND kind IN ('download.grabbed', 'download.imported', 'download.failed')
GROUP BY category_id, indexer, kind
ORDER BY category_id, indexer, kind;

-- History rows of each kind in [from, until): the grabs, imports and failures of one minute.
-- name: CountHistoryByKindBetween :many
SELECT kind, CAST(COUNT(*) AS INTEGER) AS events
FROM history
WHERE at >= sqlc.arg(from_at) AND at < sqlc.arg(until_at)
GROUP BY kind;
