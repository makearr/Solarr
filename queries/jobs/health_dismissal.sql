-- name: ListHealthDismissals :many
SELECT check_id FROM health_dismissal ORDER BY check_id;

-- name: DismissHealthCheck :exec
INSERT INTO health_dismissal (check_id, dismissed_at) VALUES (?, ?)
ON CONFLICT (check_id) DO NOTHING;

-- name: RestoreHealthCheck :exec
DELETE FROM health_dismissal WHERE check_id = ?;
