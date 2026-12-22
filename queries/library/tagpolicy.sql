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

-- name: ListTagIndexerLinks :many
SELECT tag_id, indexer_id FROM tag_indexer ORDER BY indexer_id, tag_id;

-- name: ListIndexersOfTag :many
SELECT indexer_id FROM tag_indexer WHERE tag_id = ? ORDER BY indexer_id;

-- name: DeleteIndexersOfTag :exec
DELETE FROM tag_indexer WHERE tag_id = ?;

-- name: AddTagIndexer :exec
INSERT OR IGNORE INTO tag_indexer (tag_id, indexer_id) VALUES (?, ?);

-- name: DeleteTagsOfIndexer :exec
DELETE FROM tag_indexer WHERE indexer_id = ?;

-- name: MergeTagIndexersInto :exec
INSERT OR IGNORE INTO tag_indexer (tag_id, indexer_id)
SELECT sqlc.arg(into_id), i.indexer_id FROM tag_indexer i WHERE i.tag_id = sqlc.arg(from_id);

-- name: ListTagProfileLinks :many
SELECT tag_id, quality_profile_id FROM tag_profile ORDER BY tag_id, quality_profile_id;

-- name: ListProfilesOfTag :many
SELECT quality_profile_id FROM tag_profile WHERE tag_id = ? ORDER BY quality_profile_id;

-- name: DeleteProfilesOfTag :exec
DELETE FROM tag_profile WHERE tag_id = ?;

-- name: AddTagProfile :exec
INSERT OR IGNORE INTO tag_profile (tag_id, quality_profile_id) VALUES (?, ?);

-- name: CountTagsOnProfile :one
SELECT CAST(COUNT(*) AS INTEGER) FROM tag_profile WHERE quality_profile_id = ?;

-- name: RepointTagProfiles :exec
UPDATE OR REPLACE tag_profile SET quality_profile_id = sqlc.arg(to_id) WHERE quality_profile_id = sqlc.arg(from_id);

-- A merged tag's profiles move only to a tag that chose none, so the tag that stays never ends up with two of a type.
-- name: MergeTagProfilesInto :exec
INSERT OR IGNORE INTO tag_profile (tag_id, quality_profile_id)
SELECT sqlc.arg(into_id), p.quality_profile_id FROM tag_profile p
WHERE p.tag_id = sqlc.arg(from_id) AND NOT EXISTS (SELECT 1 FROM tag_profile k WHERE k.tag_id = sqlc.arg(into_id));

-- name: ListTagWebhookLinks :many
SELECT tag_id, webhook_id FROM tag_webhook ORDER BY webhook_id, tag_id;

-- name: ListWebhooksOfTag :many
SELECT webhook_id FROM tag_webhook WHERE tag_id = ? ORDER BY webhook_id;

-- name: DeleteWebhooksOfTag :exec
DELETE FROM tag_webhook WHERE tag_id = ?;

-- name: AddTagWebhook :exec
INSERT OR IGNORE INTO tag_webhook (tag_id, webhook_id) VALUES (?, ?);

-- name: DeleteTagsOfWebhook :exec
DELETE FROM tag_webhook WHERE webhook_id = ?;

-- name: MergeTagWebhooksInto :exec
INSERT OR IGNORE INTO tag_webhook (tag_id, webhook_id)
SELECT sqlc.arg(into_id), h.webhook_id FROM tag_webhook h WHERE h.tag_id = sqlc.arg(from_id);

-- name: CountProfileOverridesOfWork :one
SELECT CAST(COUNT(*) AS INTEGER) FROM desired_profile_override p JOIN desired_item d ON d.id = p.desired_item_id
WHERE d.work_id = ?;
