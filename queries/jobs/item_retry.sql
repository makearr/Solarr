-- Per-item retry times of the sweeps (migration 0012): one day after the first failure, a week after the second, a month after the rest.

-- name: ListWaitingItems :many
SELECT item FROM item_retry WHERE scope = ? AND next_try_at > ?;

-- name: RecordItemFailure :exec
-- The seconds are ItemRetryDelays (1, 7 and 30 days); the conflict branch reads "now" back from the row it would have inserted.
INSERT INTO item_retry (scope, item, failures, next_try_at)
VALUES (sqlc.arg(scope), sqlc.arg(item), 1, CAST(sqlc.arg(now) AS INTEGER) + 86400)
ON CONFLICT (scope, item) DO UPDATE SET
  failures = item_retry.failures + 1,
  next_try_at = excluded.next_try_at - 86400 + CASE
    WHEN item_retry.failures + 1 >= 3 THEN 2592000
    WHEN item_retry.failures + 1 = 2 THEN 604800
    ELSE 86400
  END;

-- name: ClearItemFailures :exec
DELETE FROM item_retry WHERE scope = ? AND item IN (sqlc.slice(items));
