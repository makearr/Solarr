-- What a work is compared by when sources list one work under two ids.

-- name: ListWorkDuplicateFacts :many
SELECT w.id, w.media_type, w.canonical_title AS title, CAST(COALESCE(w.year, 0) AS INTEGER) AS year,
       CAST(COALESCE(w.runtime_ms, 0) AS INTEGER) AS runtime_ms, CAST(COALESCE(w.lead_person_id, 0) AS INTEGER) AS maker,
       CAST(COALESCE((SELECT p.name FROM person p WHERE p.id = w.lead_person_id), '') AS TEXT) AS maker_name,
       CAST(COALESCE(w.subtype, '') AS TEXT) AS subtype,
       CAST(COALESCE((SELECT d.text FROM work_disambiguation d WHERE d.work_id = w.id), '') AS TEXT) AS disambiguation,
       CAST(COALESCE((SELECT MIN(d.date) FROM work_date d WHERE d.work_id = w.id AND d.kind IN ('release', 'street', 'first_aired')), '') AS TEXT) AS released,
       CAST((SELECT COUNT(*) FROM work_part p WHERE p.work_id = w.id) AS INTEGER) AS parts,
       CAST((SELECT COUNT(*) FROM work_file f WHERE f.work_id = w.id) AS INTEGER) AS files,
       CAST(EXISTS (SELECT 1 FROM desired_item d WHERE d.work_id = w.id AND d.monitored = 1) AS INTEGER) AS monitored,
       CAST((SELECT COUNT(*) FROM work_field f WHERE f.work_id = w.id) AS INTEGER) AS fields
FROM work w WHERE w.id IN (SELECT value FROM json_each(sqlc.arg(ids)))
ORDER BY w.id;

-- name: ListWorkDuplicateCredits :many
SELECT DISTINCT c.work_id, c.person_id, c.role, p.name
FROM credit c JOIN person p ON p.id = c.person_id
WHERE c.work_id IN (SELECT value FROM json_each(sqlc.arg(ids)))
  AND c.role IN ('actor', 'performer', 'guest_star', 'voice', 'director', 'narrator', 'artist', 'author', 'writer')
ORDER BY c.work_id, c.person_id, c.role;

-- name: ListWorkDuplicateOrganisations :many
SELECT DISTINCT wo.work_id, wo.organisation_id, o.name
FROM work_organisation wo JOIN organisation o ON o.id = wo.organisation_id
WHERE wo.work_id IN (SELECT value FROM json_each(sqlc.arg(ids)))
ORDER BY wo.work_id, wo.organisation_id;

-- name: ListWorkDuplicateForms :many
SELECT work_id, value FROM work_classification
WHERE kind = 'secondary' AND work_id IN (SELECT value FROM json_each(sqlc.arg(ids)))
ORDER BY work_id, value;

-- A work new in the last day is looked at again each hour, as its credits arrive after it; every other once a week.
-- name: ListWorksToIndexForDuplicates :many
SELECT w.id FROM work w
LEFT JOIN work_duplicate_check c ON c.work_id = w.id
WHERE w.media_type IN (SELECT value FROM json_each(sqlc.arg(media_types)))
  AND (c.work_id IS NULL OR w.updated_at > c.indexed_at OR c.indexed_at < sqlc.arg(week_ago)
       OR (w.added_at > sqlc.arg(day_ago) AND c.indexed_at < sqlc.arg(hour_ago)))
ORDER BY w.id
LIMIT sqlc.arg(page_size);

-- name: DeleteWorkTitleKeys :exec
DELETE FROM work_title_key WHERE work_id = ?;

-- name: AddWorkTitleKey :exec
INSERT OR IGNORE INTO work_title_key (media_type, key, work_id, strong) VALUES (?, ?, ?, ?);

-- name: SetWorkDuplicateIndexed :exec
INSERT INTO work_duplicate_check (work_id, indexed_at, judged_at) VALUES (?, ?, 0)
ON CONFLICT (work_id) DO UPDATE SET indexed_at = excluded.indexed_at, judged_at = 0;

-- name: SetWorkDuplicateJudged :exec
UPDATE work_duplicate_check SET judged_at = ? WHERE work_id = ?;

-- name: ForgetWorkDuplicateCheck :exec
DELETE FROM work_duplicate_check WHERE work_id = ?;

-- name: ListWorksToJudgeForDuplicates :many
SELECT c.work_id FROM work_duplicate_check c
WHERE c.judged_at = 0
ORDER BY c.work_id
LIMIT sqlc.arg(page_size);

-- name: ListWorkTitleKeys :many
SELECT key, strong FROM work_title_key WHERE work_id = ?;

-- name: CountWorksWithTitleKey :one
SELECT CAST(COUNT(*) AS INTEGER) FROM work_title_key WHERE media_type = ? AND key = ? AND strong = 1;

-- name: ListWorksWithTitleKey :many
SELECT work_id FROM work_title_key WHERE media_type = ? AND key = ? ORDER BY work_id LIMIT ?;

-- name: IsWorkMergeRefused :one
SELECT CAST(EXISTS (SELECT 1 FROM work_merge_refused WHERE low_id = ? AND high_id = ?) AS INTEGER);

-- name: RefuseWorkMerge :exec
INSERT OR IGNORE INTO work_merge_refused (low_id, high_id, refused_at) VALUES (?, ?, ?);

-- What was refused of a work merged away holds for the work that took it over.
-- name: ListWorkMergeRefusals :many
SELECT CAST(CASE WHEN r.low_id = sqlc.arg(work_id) THEN r.high_id ELSE r.low_id END AS INTEGER) AS other_id
FROM work_merge_refused r WHERE r.low_id = sqlc.arg(work_id) OR r.high_id = sqlc.arg(work_id);

-- name: DeleteComparedMergeSuggestion :exec
DELETE FROM work_merge_suggestion WHERE work_id = ? AND reason <> '';

-- name: SetComparedMergeSuggestion :exec
INSERT INTO work_merge_suggestion (work_id, into_work_id, found_at, kind, reason, score) VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT (work_id) DO UPDATE SET into_work_id = excluded.into_work_id, found_at = excluded.found_at,
  kind = excluded.kind, reason = excluded.reason, score = excluded.score
WHERE excluded.score >= work_merge_suggestion.score;

-- name: DeleteMergeSuggestionBetween :exec
DELETE FROM work_merge_suggestion
WHERE (work_id = sqlc.arg(first_id) AND into_work_id = sqlc.arg(second_id))
   OR (work_id = sqlc.arg(second_id) AND into_work_id = sqlc.arg(first_id));

-- name: ListMergeSuggestions :many
SELECT s.work_id, s.into_work_id, s.kind, s.reason, s.score,
       a.canonical_title AS title, CAST(COALESCE(a.year, 0) AS INTEGER) AS year,
       b.canonical_title AS into_title, CAST(COALESCE(b.year, 0) AS INTEGER) AS into_year,
       CAST(COALESCE(pa.name, '') AS TEXT) AS lead_name, CAST(COALESCE(pb.name, '') AS TEXT) AS into_lead_name,
       CAST((SELECT COUNT(*) FROM work_file f WHERE f.work_id = a.id) AS INTEGER) AS files,
       CAST((SELECT COUNT(*) FROM work_file f WHERE f.work_id = b.id) AS INTEGER) AS into_files
FROM work_merge_suggestion s
JOIN work a ON a.id = s.work_id
JOIN work b ON b.id = s.into_work_id
LEFT JOIN person pa ON pa.id = a.lead_person_id
LEFT JOIN person pb ON pb.id = b.lead_person_id
WHERE a.media_type = sqlc.arg(media_type) AND s.kind <> 'version'
  AND (CAST(sqlc.arg(category_id) AS INTEGER) = 0 OR EXISTS (SELECT 1 FROM desired_item d
       WHERE d.category_id = sqlc.arg(category_id) AND d.work_id IN (s.work_id, s.into_work_id)))
  AND (CAST(sqlc.arg(reason) AS TEXT) = '' OR s.kind = sqlc.arg(reason) OR instr(',' || s.reason || ',', ',' || sqlc.arg(reason) || ',') > 0)
  AND (s.score < sqlc.arg(after_score) OR (s.score = sqlc.arg(after_score) AND s.work_id > sqlc.arg(after_id)))
ORDER BY s.score DESC, s.work_id
LIMIT sqlc.arg(page_size);

-- name: CountMergeSuggestions :one
SELECT CAST(COUNT(*) AS INTEGER) FROM work_merge_suggestion s JOIN work a ON a.id = s.work_id
WHERE a.media_type = sqlc.arg(media_type) AND s.kind <> 'version'
  AND (CAST(sqlc.arg(category_id) AS INTEGER) = 0 OR EXISTS (SELECT 1 FROM desired_item d
       WHERE d.category_id = sqlc.arg(category_id) AND d.work_id IN (s.work_id, s.into_work_id)))
  AND (CAST(sqlc.arg(reason) AS TEXT) = '' OR s.kind = sqlc.arg(reason) OR instr(',' || s.reason || ',', ',' || sqlc.arg(reason) || ',') > 0);

-- name: ListWorkDuplicateCastAliases :many
SELECT DISTINCT c.work_id, c.person_id, a.alias
FROM credit c JOIN person_alias a ON a.person_id = c.person_id
WHERE c.work_id IN (SELECT value FROM json_each(sqlc.arg(ids)))
  AND c.role IN ('actor', 'performer', 'guest_star', 'voice', 'director', 'narrator', 'artist', 'author', 'writer')
ORDER BY c.work_id, c.person_id, a.alias;
