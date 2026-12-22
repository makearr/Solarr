-- What the tags of a work say: the tags it carries, then those of who it comes from, each with every tag above it.

-- name: ListTagsInEffectOnWork :many
WITH origin AS (
  SELECT a.tag_id, 0 AS inherited, '' AS via FROM tag_assignment a
  WHERE a.subject_type = 'work' AND a.subject_id = sqlc.arg(work_id)
  UNION ALL
  SELECT a.tag_id, 1 AS inherited, p.name AS via FROM tag_assignment a JOIN person p ON p.id = a.subject_id
  WHERE a.subject_type = 'person' AND a.subject_id IN (
    SELECT c.person_id FROM work w
    JOIN credit c ON c.work_id = w.id AND c.edition_id = 0 AND c.part_id = 0
    WHERE w.id = sqlc.arg(work_id)
      AND c.role IN (SELECT l.role FROM credit l WHERE l.work_id = w.id AND l.person_id = w.lead_person_id)
    UNION SELECT lead_person_id FROM work WHERE work.id = sqlc.arg(work_id))
  UNION ALL
  SELECT a.tag_id, 1 AS inherited, o.name AS via FROM tag_assignment a JOIN organisation o ON o.id = a.subject_id
  WHERE a.subject_type = 'organisation'
    AND a.subject_id IN (SELECT organisation_id FROM work_organisation WHERE work_id = sqlc.arg(work_id))
)
SELECT t.id, t.name, CAST(origin.inherited AS INTEGER) AS inherited, CAST(c.depth AS INTEGER) AS depth, CAST(origin.via AS TEXT) AS via
FROM origin JOIN tag_closure c ON c.descendant_id = origin.tag_id JOIN tag t ON t.id = c.ancestor_id
ORDER BY origin.inherited, c.depth, t.name COLLATE NOCASE, t.id, origin.via;
