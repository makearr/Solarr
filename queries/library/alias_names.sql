-- name: AddOrganisationAlias :exec
INSERT OR IGNORE INTO organisation_alias (organisation_id, alias, alias_key, source) VALUES (?, ?, ?, ?);

-- name: FindOrganisationsByAlias :many
SELECT DISTINCT o.id FROM organisation_alias a
JOIN organisation o ON o.id = a.organisation_id
WHERE o.kind = ? AND a.alias_key = ?
ORDER BY o.id LIMIT 2;

-- name: FindOrganisationNamesByAlias :many
SELECT DISTINCT o.name FROM organisation_alias a
JOIN organisation o ON o.id = a.organisation_id
WHERE o.kind = ? AND a.alias_key = ?
ORDER BY o.name LIMIT 2;

-- name: AddCollectionAlias :exec
INSERT OR IGNORE INTO collection_alias (collection_id, alias, language, source) VALUES (?, ?, ?, ?);

-- name: DeleteCollectionAliases :exec
DELETE FROM collection_alias WHERE collection_id = ? AND source = ?;

-- name: ListCollectionAliases :many
SELECT collection_id, alias, language, source FROM collection_alias
WHERE collection_id IN (SELECT value FROM json_each(sqlc.arg(collection_ids)))
ORDER BY collection_id, alias;

-- name: ListAliasBacklog :many
SELECT b.entity, b.entity_id,
  CAST(COALESCE(w.media_type, '') AS TEXT) AS media_type,
  CAST(COALESCE((SELECT d.category_id FROM desired_item d WHERE d.work_id = w.id ORDER BY d.id LIMIT 1), 0) AS INTEGER) AS category_id,
  CAST(COALESCE((SELECT e.external_id FROM organisation_external_id e WHERE b.entity = 'label' AND e.organisation_id = b.entity_id AND e.provider = 'musicbrainz:label' LIMIT 1), '') AS TEXT) AS external_id
FROM alias_backlog b
LEFT JOIN work w ON b.entity = 'work' AND w.id = b.entity_id
WHERE b.not_before <= ?
ORDER BY b.not_before, b.entity, b.entity_id
LIMIT ?;

-- name: DropAliasBacklog :exec
DELETE FROM alias_backlog WHERE entity = ? AND entity_id = ?;

-- name: PutOffAliasBacklog :exec
UPDATE alias_backlog SET not_before = ? WHERE entity = ? AND entity_id = ?;

-- name: ListAliasesOfOrganisation :many
SELECT DISTINCT a.alias FROM organisation o
JOIN organisation_alias a ON a.organisation_id = o.id
WHERE o.name = sqlc.arg(name) COLLATE NOCASE AND o.kind = sqlc.arg(kind)
ORDER BY a.alias;

-- name: ListAliasesOfWorkCredits :many
SELECT DISTINCT a.alias FROM credit c
JOIN person_alias a ON a.person_id = c.person_id
WHERE c.work_id = sqlc.arg(work_id) AND c.role = sqlc.arg(role)
ORDER BY a.alias;
