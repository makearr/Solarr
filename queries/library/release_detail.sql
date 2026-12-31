-- name: SetEditionDetail :exec
INSERT INTO edition_detail (edition_id, disambiguation, packaging, language, script)
VALUES (?, ?, ?, ?, ?)
ON CONFLICT (edition_id) DO UPDATE SET
  disambiguation = excluded.disambiguation,
  packaging = excluded.packaging,
  language = excluded.language,
  script = excluded.script;

-- name: ListEditionDetailsOfWork :many
SELECT d.edition_id, d.disambiguation, d.packaging, d.language, d.script
FROM edition e JOIN edition_detail d ON d.edition_id = e.id
WHERE e.work_id = ?;

-- name: SetEditionAdvisory :exec
INSERT INTO edition_advisory (edition_id, advisory)
VALUES (?, ?)
ON CONFLICT (edition_id) DO UPDATE SET advisory = excluded.advisory;

-- name: ClearEditionAdvisory :exec
DELETE FROM edition_advisory WHERE edition_id = ?;

-- name: ListEditionAdvisoriesOfWork :many
SELECT a.edition_id, a.advisory
FROM edition e JOIN edition_advisory a ON a.edition_id = e.id
WHERE e.work_id = ?;

-- name: SetWorkPartDetail :exec
INSERT INTO work_part_detail (part_id, medium_title, artist_credit)
VALUES (?, ?, ?)
ON CONFLICT (part_id) DO UPDATE SET
  medium_title = excluded.medium_title,
  artist_credit = excluded.artist_credit;

-- name: GetWorkPartDetail :one
SELECT part_id, medium_title, artist_credit
FROM work_part_detail WHERE part_id = ?;

-- name: ListWorkPartDetails :many
SELECT part_id, medium_title, artist_credit
FROM work_part_detail
WHERE part_id IN (sqlc.slice('part_ids'))
ORDER BY part_id;

-- name: SetWorkDisambiguation :exec
INSERT INTO work_disambiguation (work_id, text) VALUES (?, ?)
ON CONFLICT (work_id) DO UPDATE SET text = excluded.text;

-- name: DeleteWorkDisambiguation :exec
DELETE FROM work_disambiguation WHERE work_id = ?;

-- name: ListWorkDisambiguation :many
SELECT text FROM work_disambiguation WHERE work_id = ?;
