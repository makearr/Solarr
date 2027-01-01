-- What corrections taught (internal/identify/learned).

-- name: InsertLearnedRule :one
INSERT INTO learned_rule (category_id, kind, key, shown, refuses, provider, external_id, work_id, title, over_provider,
                          origin, state, created_at, part_group, part)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
RETURNING id;

-- name: LearnedRulesByKey :many
SELECT id, category_id, kind, key, shown, refuses, provider, external_id, work_id, title, over_provider, origin, state,
       created_at, applied_count, applied_at, part_group, part
FROM learned_rule WHERE key IN (sqlc.slice('keys')) ORDER BY id;

-- name: ActiveProviderRules :many
SELECT id, category_id, kind, key, shown, refuses, provider, external_id, work_id, title, over_provider, origin, state,
       created_at, applied_count, applied_at, part_group, part
FROM learned_rule WHERE kind = 'provider' AND state = 'active' ORDER BY id;

-- name: ListLearnedRules :many
SELECT id, category_id, kind, key, shown, refuses, provider, external_id, work_id, title, over_provider, origin, state,
       created_at, applied_count, applied_at, part_group, part
FROM learned_rule
WHERE id < sqlc.arg('before')
  AND (CAST(sqlc.arg('state') AS TEXT) = '' OR state = CAST(sqlc.arg('state') AS TEXT))
  AND (CAST(sqlc.arg('category_id') AS INTEGER) = 0 OR category_id = CAST(sqlc.arg('category_id') AS INTEGER))
  AND (CAST(sqlc.arg('words') AS TEXT) = '' OR instr(lower(shown || ' ' || title), CAST(sqlc.arg('words') AS TEXT)) > 0)
ORDER BY id DESC LIMIT sqlc.arg('page');

-- name: GetLearnedRule :one
SELECT id, category_id, kind, key, shown, refuses, provider, external_id, work_id, title, over_provider, origin, state,
       created_at, applied_count, applied_at, part_group, part
FROM learned_rule WHERE id = ?;

-- name: DeleteLearnedRule :execrows
DELETE FROM learned_rule WHERE id = ?;

-- name: SetLearnedRuleState :execrows
UPDATE learned_rule SET state = sqlc.arg('state') WHERE id = sqlc.arg('id') AND state = 'suggested';

-- name: MarkLearnedRuleApplied :exec
UPDATE learned_rule SET applied_count = applied_count + 1, applied_at = sqlc.arg('at') WHERE id = sqlc.arg('id');

-- name: CountWorkParts :one
SELECT CAST(COUNT(*) AS INTEGER) FROM (SELECT 1 FROM work_part WHERE work_id = ? LIMIT 2);

-- The works a file is on that a person or a source named: an unverified placeholder is no decision to defend.
-- name: AnomalyFileWorks :many
SELECT w.id, w.canonical_title,
       EXISTS (SELECT 1 FROM work_external_id x WHERE x.work_id = w.id AND x.provider = sqlc.arg('provider') AND x.external_id = sqlc.arg('external_id')) AS named
FROM work_file wf JOIN work w ON w.id = wf.work_id
WHERE wf.media_object_id = sqlc.arg('media_object_id')
  AND NOT EXISTS (SELECT 1 FROM work_external_id l WHERE l.work_id = w.id AND l.provider >= 'local:' AND l.provider < 'local;')
ORDER BY w.id;

-- The one credited first: the artist or author a correction's other name belongs to.
-- name: LearnedMaker :one
SELECT p.id, p.name FROM work w JOIN person p ON p.id = w.lead_person_id WHERE w.id = ?;

-- name: DeleteCorrectionAlias :exec
DELETE FROM person_alias WHERE person_id = ? AND alias = ? AND source = 'correction';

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

-- Works of the first list that share a series or franchise with one of the second, or are related to it. A person's own
-- collections say nothing of kinship.
-- name: WorksRelatedTo :many
SELECT m.work_id FROM collection_member m
JOIN collection c ON c.id = m.collection_id AND c.kind <> 'custom'
JOIN collection_member s ON s.collection_id = m.collection_id AND s.work_id <> m.work_id
WHERE m.work_id IN (SELECT value FROM json_each(sqlc.arg('works'))) AND s.work_id IN (SELECT value FROM json_each(sqlc.arg('others')))
UNION
SELECT from_id FROM relationship
WHERE kind = 'related_series' AND from_type = 'work' AND to_type = 'work' AND from_id IN (SELECT value FROM json_each(sqlc.arg('works')))
  AND to_id IN (SELECT value FROM json_each(sqlc.arg('others')))
UNION
SELECT to_id FROM relationship
WHERE kind = 'related_series' AND to_type = 'work' AND from_type = 'work' AND to_id IN (SELECT value FROM json_each(sqlc.arg('works')))
  AND from_id IN (SELECT value FROM json_each(sqlc.arg('others')));

-- name: WorksWithParts :many
SELECT DISTINCT work_id FROM work_part WHERE work_id IN (SELECT value FROM json_each(sqlc.arg('works')));

-- name: WorksOfTheSameMaker :many
SELECT DISTINCT w.id FROM work w
JOIN work o ON o.lead_person_id = w.lead_person_id AND o.id <> w.id
WHERE w.id IN (SELECT value FROM json_each(sqlc.arg('works'))) AND o.id IN (SELECT value FROM json_each(sqlc.arg('others')));

-- name: AnomalyWorkRoot :one
SELECT lp.root_folder_id FROM work_file wf JOIN library_path lp ON lp.media_object_id = wf.media_object_id
WHERE wf.work_id = ? ORDER BY lp.root_folder_id LIMIT 1;

-- The works with files whose year, part dates or length can be judged.
-- name: AnomalyWorks :many
SELECT w.id, w.canonical_title, CAST(COALESCE(w.year, 0) AS INTEGER) AS year,
       CAST(COALESCE(w.runtime_ms, 0) AS INTEGER) AS runtime_ms,
       CAST(COALESCE(MAX(o.duration_ms), 0) AS INTEGER) AS duration_ms,
       CAST(MIN(lp.root_folder_id) AS INTEGER) AS root_folder_id,
       CAST(EXISTS (SELECT 1 FROM work_part p WHERE p.work_id = w.id) AS INTEGER) AS parted,
       CAST(COALESCE((SELECT MIN(p.date) FROM work_part p WHERE p.work_id = w.id AND p.date <> ''
                      AND (p.date < sqlc.arg('earliest') OR p.date >= sqlc.arg('latest'))), '') AS TEXT) AS bad_date
FROM work w
JOIN work_file wf ON wf.work_id = w.id
JOIN media_object o ON o.id = wf.media_object_id
JOIN library_path lp ON lp.media_object_id = o.id AND lp.missing_since IS NULL
WHERE w.id > sqlc.arg('after')
GROUP BY w.id ORDER BY w.id LIMIT sqlc.arg('page');
