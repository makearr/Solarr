-- name: AddOrganisationAlias :exec
INSERT OR IGNORE INTO organisation_alias (organisation_id, alias, alias_key, source) VALUES (?, ?, ?, ?);

-- name: FindOrganisationsByAlias :many
SELECT DISTINCT o.id FROM organisation_alias a
JOIN organisation o ON o.id = a.organisation_id
WHERE o.kind = ? AND a.alias_key = ?
ORDER BY o.id LIMIT 2;

-- name: AddCollectionAlias :exec
INSERT OR IGNORE INTO collection_alias (collection_id, alias, language, source) VALUES (?, ?, ?, ?);

-- name: DeleteCollectionAliases :exec
DELETE FROM collection_alias WHERE collection_id = ? AND source = ?;

-- name: ListCollectionAliases :many
SELECT collection_id, alias, language, source FROM collection_alias
WHERE collection_id IN (SELECT value FROM json_each(sqlc.arg(collection_ids)))
ORDER BY collection_id, alias;
