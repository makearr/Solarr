-- What corrections taught (internal/identify/learned).

-- name: InsertLearnedRule :one
INSERT INTO learned_rule (category_id, kind, key, shown, refuses, provider, external_id, work_id, title, over_provider,
                          origin, state, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
RETURNING id;

-- name: LearnedRulesByKey :many
SELECT id, category_id, kind, key, shown, refuses, provider, external_id, work_id, title, over_provider, origin, state,
       created_at, applied_count, applied_at
FROM learned_rule WHERE key IN (sqlc.slice('keys')) ORDER BY id;

-- name: ActiveProviderRules :many
SELECT id, category_id, kind, key, shown, refuses, provider, external_id, work_id, title, over_provider, origin, state,
       created_at, applied_count, applied_at
FROM learned_rule WHERE kind = 'provider' AND state = 'active' ORDER BY id;

-- name: ListLearnedRules :many
SELECT id, category_id, kind, key, shown, refuses, provider, external_id, work_id, title, over_provider, origin, state,
       created_at, applied_count, applied_at
FROM learned_rule
WHERE id < sqlc.arg('before')
  AND (CAST(sqlc.arg('state') AS TEXT) = '' OR state = CAST(sqlc.arg('state') AS TEXT))
  AND (CAST(sqlc.arg('category_id') AS INTEGER) = 0 OR category_id = CAST(sqlc.arg('category_id') AS INTEGER))
  AND (CAST(sqlc.arg('words') AS TEXT) = '' OR instr(lower(shown || ' ' || title), CAST(sqlc.arg('words') AS TEXT)) > 0)
ORDER BY id DESC LIMIT sqlc.arg('page');

-- name: GetLearnedRule :one
SELECT id, category_id, kind, key, shown, refuses, provider, external_id, work_id, title, over_provider, origin, state,
       created_at, applied_count, applied_at
FROM learned_rule WHERE id = ?;

-- name: DeleteLearnedRule :execrows
DELETE FROM learned_rule WHERE id = ?;

-- name: SetLearnedRuleState :execrows
UPDATE learned_rule SET state = sqlc.arg('state') WHERE id = sqlc.arg('id') AND state = 'suggested';

-- name: MarkLearnedRuleApplied :exec
UPDATE learned_rule SET applied_count = applied_count + 1, applied_at = sqlc.arg('at') WHERE id = sqlc.arg('id');

-- name: CountWorkParts :one
SELECT CAST(COUNT(*) AS INTEGER) FROM (SELECT 1 FROM work_part WHERE work_id = ? LIMIT 2);

-- name: LearnedWorkTitle :one
SELECT canonical_title FROM work WHERE id = ?;

-- name: LearnedWorkPaths :many
SELECT DISTINCT lp.rel_path FROM work_file wf
JOIN library_path lp ON lp.media_object_id = wf.media_object_id
WHERE wf.work_id = ? ORDER BY lp.rel_path LIMIT 200;

-- name: LearnedFolderPaths :many
SELECT DISTINCT wf.work_id, lp.rel_path FROM library_path lp
JOIN work_file wf ON wf.media_object_id = lp.media_object_id
WHERE lp.root_folder_id = sqlc.arg('root_folder_id') AND lp.rel_path >= sqlc.arg('from_path') AND lp.rel_path < sqlc.arg('to_path')
ORDER BY wf.work_id, lp.rel_path LIMIT 500;
