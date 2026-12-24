-- What rules saw and did. Column lists follow table order.

-- name: AddRuleEvent :exec
INSERT INTO rule_event (event, at, facts) VALUES (?, ?, ?);

-- name: TrimRuleEvents :exec
DELETE FROM rule_event WHERE rule_event.event = sqlc.arg(event) AND rule_event.id NOT IN (
  SELECT e.id FROM rule_event e WHERE e.event = sqlc.arg(event) ORDER BY e.id DESC LIMIT sqlc.arg(keep));

-- name: ListRuleEvents :many
SELECT id, event, at, facts FROM rule_event WHERE event = ? ORDER BY id DESC LIMIT ?;

-- name: AddRuleRun :exec
INSERT INTO rule_run (rule_id, at, event, subject, outcome) VALUES (?, ?, ?, ?, ?);

-- name: TrimRuleRuns :exec
DELETE FROM rule_run WHERE rule_run.rule_id = sqlc.arg(rule_id) AND rule_run.id NOT IN (
  SELECT r.id FROM rule_run r WHERE r.rule_id = sqlc.arg(rule_id) ORDER BY r.id DESC LIMIT sqlc.arg(keep));

-- name: ListRuleRuns :many
SELECT id, rule_id, at, event, subject, outcome FROM rule_run WHERE rule_id = ? ORDER BY id DESC LIMIT ?;

-- name: CountRuleRunsSince :one
SELECT CAST(COUNT(*) AS INTEGER) FROM rule_run WHERE rule_id = ? AND outcome = ? AND at > ?;

-- name: DeleteRuleRunsOf :exec
DELETE FROM rule_run WHERE rule_id = ?;
