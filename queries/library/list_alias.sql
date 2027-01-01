-- name: AddListAlias :exec
INSERT INTO list_alias (list_id, category_id, media_type, entity, name, name_key, provider, external_id, part_ref, alias, alias_key, language, kind, confidence)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: DeleteListAliasChunk :execrows
DELETE FROM list_alias WHERE id IN (SELECT a.id FROM list_alias a WHERE a.list_id = sqlc.arg(list_id) LIMIT sqlc.arg(chunk));

-- The external ids the library holds works under, what a bulk dump is narrowed to.
-- name: ListHeldExternalIDs :many
SELECT x.external_id, w.media_type FROM work_external_id x JOIN work w ON w.id = x.work_id WHERE x.provider = ?;

-- name: ListTitlesByListedID :many
SELECT w.id AS work_id, a.alias, w.year
FROM list_alias a
JOIN work_external_id x ON x.provider = a.provider AND x.external_id = a.external_id
JOIN work w ON w.id = x.work_id
WHERE a.provider <> '' AND a.entity = 'work' AND a.media_type = sqlc.arg(media_type) AND w.media_type = a.media_type
  AND a.category_id IN (0, sqlc.arg(category_id))
  AND EXISTS (SELECT 1 FROM desired_item d WHERE d.work_id = w.id AND d.category_id = sqlc.arg(category_id));

-- name: ListTitlesByListedName :many
SELECT name_key, alias FROM list_alias
WHERE media_type = sqlc.arg(media_type) AND entity = 'work' AND name_key <> '' AND category_id IN (0, sqlc.arg(category_id))
  AND name_key IN (SELECT value FROM json_each(sqlc.arg(name_keys)));

-- name: ListListedAliasesByID :many
SELECT a.entity, a.part_ref, a.alias
FROM work_external_id x
JOIN list_alias a ON a.provider = x.provider AND a.external_id = x.external_id
JOIN work w ON w.id = x.work_id
WHERE x.work_id = sqlc.arg(work_id) AND a.provider <> '' AND a.media_type = w.media_type AND a.entity <> 'person'
  AND (a.category_id = 0 OR EXISTS (SELECT 1 FROM desired_item d WHERE d.work_id = w.id AND d.category_id = a.category_id));

-- name: ListListedAliasesByName :many
SELECT a.entity, a.part_ref, a.alias
FROM work w
JOIN list_alias a ON a.media_type = w.media_type AND a.name_key = sqlc.arg(name_key)
WHERE w.id = sqlc.arg(work_id) AND a.name_key <> '' AND a.entity IN ('work', 'part')
  AND (a.category_id = 0 OR EXISTS (SELECT 1 FROM desired_item d WHERE d.work_id = w.id AND d.category_id = a.category_id));

-- The people a list says go by a name, by their id or by the name the list knows them by.
-- name: ListListedPersonAliases :many
SELECT name, provider, external_id FROM list_alias
WHERE entity = 'person' AND alias_key = sqlc.arg(alias_key);

-- name: FindIdentifiedPeopleByExternalID :many
SELECT x.person_id FROM person_external_id x WHERE x.provider = ? AND x.external_id = ? AND x.provider NOT LIKE 'local:%' LIMIT 2;

-- The library's own aliases, a page at a time, for the export.
-- name: ExportWorkAliases :many
SELECT t.id, w.id AS work_id, w.media_type, w.canonical_title, t.title, COALESCE(t.language, '') AS language, t.kind
FROM work_title t JOIN work w ON w.id = t.work_id
WHERE t.id > sqlc.arg(after_id) AND t.kind <> 'primary'
ORDER BY t.id LIMIT sqlc.arg(page);

-- name: ExportPartAliases :many
SELECT t.id, w.id AS work_id, w.media_type, w.canonical_title, p.media_ref, t.title, COALESCE(t.language, '') AS language
FROM work_part_title t JOIN work_part p ON p.id = t.part_id JOIN work w ON w.id = p.work_id
WHERE t.id > sqlc.arg(after_id)
ORDER BY t.id LIMIT sqlc.arg(page);

-- name: ExportPersonAliases :many
SELECT a.person_id, p.name, a.alias
FROM person_alias a JOIN person p ON p.id = a.person_id
WHERE (a.person_id > sqlc.arg(after_person)) OR (a.person_id = sqlc.arg(after_person) AND a.alias > sqlc.arg(after_alias))
ORDER BY a.person_id, a.alias LIMIT sqlc.arg(page);

-- name: ExportWorkIDs :many
SELECT work_id, provider, external_id FROM work_external_id
WHERE work_id IN (SELECT value FROM json_each(sqlc.arg(work_ids))) AND provider NOT LIKE 'local:%'
ORDER BY work_id, provider;

-- The names works of one media type are stored under, to narrow a dump that files its titles by name.
-- name: ListCanonicalTitlesOfType :many
SELECT canonical_title FROM work WHERE media_type = ?;

-- The aliases a provider delivered as one field, newline separated (MusicBrainz).
-- name: ExportFieldAliases :many
SELECT f.work_id, f.provider, w.media_type, w.canonical_title, f.value
FROM work_field f JOIN work w ON w.id = f.work_id
WHERE f.field = sqlc.arg(field) AND ((f.work_id > sqlc.arg(after_work)) OR (f.work_id = sqlc.arg(after_work) AND f.provider > sqlc.arg(after_provider)))
ORDER BY f.work_id, f.provider LIMIT sqlc.arg(page);

-- name: ListNamesByListedAlias :many
SELECT DISTINCT name FROM list_alias
WHERE entity = 'work' AND alias_key = ? AND media_type = ? AND name <> '' AND category_id IN (0, ?)
ORDER BY name LIMIT 3;

-- Every title of the works of a type, what a mistyped search term is compared with.
-- name: ListTitlePageOfType :many
SELECT t.id, t.title FROM work_title t JOIN work w ON w.id = t.work_id
WHERE w.media_type = sqlc.arg(media_type) AND t.id > sqlc.arg(after_id)
ORDER BY t.id LIMIT sqlc.arg(page);

-- name: ListListedNamePage :many
SELECT id, name, alias FROM list_alias
WHERE media_type = sqlc.arg(media_type) AND entity = 'work' AND category_id IN (0, sqlc.arg(category_id)) AND id > sqlc.arg(after_id)
ORDER BY id LIMIT sqlc.arg(page);

-- What the lists call a work of this name, whether the library holds it or not.
-- name: ListListedAliasesOfName :many
SELECT DISTINCT alias FROM list_alias
WHERE media_type = sqlc.arg(media_type) AND entity = 'work' AND name_key = sqlc.arg(name_key) AND name_key <> '' AND category_id IN (0, sqlc.arg(category_id))
ORDER BY alias LIMIT 500;
