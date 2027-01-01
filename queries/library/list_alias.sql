-- name: AddListAlias :exec
INSERT INTO list_alias (list_id, category_id, media_type, entity, name, name_key, provider, external_id, part_ref, alias, alias_key, language, kind, confidence, rank)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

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
  AND EXISTS (SELECT 1 FROM desired_item d WHERE d.work_id = w.id AND d.category_id = sqlc.arg(category_id))
  AND (a.rank = 1 OR NOT EXISTS (SELECT 1 FROM list_alias u WHERE u.entity = a.entity AND u.alias_key = a.alias_key AND u.media_type = a.media_type AND u.rank > a.rank));

-- name: ListTitlesByListedName :many
SELECT a.name_key, a.alias, a.provider, a.external_id FROM list_alias a
WHERE a.media_type = sqlc.arg(media_type) AND a.entity = 'work' AND a.name_key <> '' AND a.category_id IN (0, sqlc.arg(category_id))
  AND a.name_key IN (SELECT value FROM json_each(sqlc.arg(name_keys)))
  AND (a.rank = 1 OR NOT EXISTS (SELECT 1 FROM list_alias u WHERE u.entity = a.entity AND u.alias_key = a.alias_key AND u.media_type = a.media_type AND u.rank > a.rank));

-- name: ListListedAliasesByID :many
SELECT a.entity, a.part_ref, a.alias
FROM work_external_id x
JOIN list_alias a ON a.provider = x.provider AND a.external_id = x.external_id
JOIN work w ON w.id = x.work_id
WHERE x.work_id = sqlc.arg(work_id) AND a.provider <> '' AND a.media_type = w.media_type AND a.entity <> 'person'
  AND (a.category_id = 0 OR EXISTS (SELECT 1 FROM desired_item d WHERE d.work_id = w.id AND d.category_id = a.category_id))
  AND (a.rank = 1 OR NOT EXISTS (SELECT 1 FROM list_alias u WHERE u.entity = a.entity AND u.alias_key = a.alias_key AND u.media_type = a.media_type AND u.rank > a.rank));

-- name: ListListedAliasesByName :many
SELECT a.entity, a.part_ref, a.alias
FROM work w
JOIN list_alias a ON a.media_type = w.media_type AND a.name_key = sqlc.arg(name_key)
WHERE w.id = sqlc.arg(work_id) AND a.name_key <> '' AND a.entity IN ('work', 'part')
  AND NOT (a.provider <> '' AND EXISTS (SELECT 1 FROM work_external_id x WHERE x.work_id = w.id AND x.provider = a.provider AND x.external_id <> a.external_id))
  AND (a.category_id = 0 OR EXISTS (SELECT 1 FROM desired_item d WHERE d.work_id = w.id AND d.category_id = a.category_id))
  AND (a.rank = 1 OR NOT EXISTS (SELECT 1 FROM list_alias u WHERE u.entity = a.entity AND u.alias_key = a.alias_key AND u.media_type = a.media_type AND u.rank > a.rank));

-- The music people a list says go by a name, by their id or by the name the list knows them by.
-- name: ListListedPersonAliases :many
SELECT a.name, a.provider, a.external_id FROM list_alias a
WHERE a.entity = 'person' AND a.alias_key = sqlc.arg(alias_key) AND a.media_type IN ('music', 'any')
  AND (a.rank = 1 OR NOT EXISTS (SELECT 1 FROM list_alias u WHERE u.entity = a.entity AND u.alias_key = a.alias_key AND u.media_type = a.media_type AND u.rank > a.rank));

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

-- name: ListExternalIDsOfWorks :many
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
SELECT DISTINCT a.name FROM list_alias a
WHERE a.entity = 'work' AND a.alias_key = ? AND a.media_type = ? AND a.name <> '' AND a.category_id IN (0, ?)
  AND (a.rank = 1 OR NOT EXISTS (SELECT 1 FROM list_alias u WHERE u.entity = a.entity AND u.alias_key = a.alias_key AND u.media_type = a.media_type AND u.rank > a.rank))
ORDER BY a.name LIMIT 3;

-- Every title of the works of a type, what a mistyped search term is compared with.
-- name: ListTitlePageOfType :many
SELECT t.id, t.title FROM work_title t JOIN work w ON w.id = t.work_id
WHERE w.media_type = sqlc.arg(media_type) AND t.id > sqlc.arg(after_id)
ORDER BY t.id LIMIT sqlc.arg(page);

-- name: ListListedNamePage :many
SELECT a.id, a.name, a.alias FROM list_alias a
WHERE a.media_type = sqlc.arg(media_type) AND a.entity = 'work' AND a.category_id IN (0, sqlc.arg(category_id)) AND a.id > sqlc.arg(after_id)
  AND (a.rank = 1 OR NOT EXISTS (SELECT 1 FROM list_alias u WHERE u.entity = a.entity AND u.alias_key = a.alias_key AND u.media_type = a.media_type AND u.rank > a.rank))
ORDER BY a.id LIMIT sqlc.arg(page);

-- What the lists call a work of this name, whether the library holds it or not.
-- name: ListListedAliasesOfName :many
SELECT DISTINCT a.alias FROM list_alias a
WHERE a.media_type = sqlc.arg(media_type) AND a.entity = 'work' AND a.name_key = sqlc.arg(name_key) AND a.name_key <> '' AND a.category_id IN (0, sqlc.arg(category_id))
  AND (a.rank = 1 OR NOT EXISTS (SELECT 1 FROM list_alias u WHERE u.entity = a.entity AND u.alias_key = a.alias_key AND u.media_type = a.media_type AND u.rank > a.rank))
ORDER BY a.alias LIMIT 500;

-- The other names organisations of a kind go by in the lists, either way round.
-- name: ListListedOrganisationNames :many
SELECT a.name, a.alias, a.kind FROM list_alias a
WHERE a.entity = sqlc.arg(entity) AND (a.alias_key = sqlc.arg(key) OR a.name_key = sqlc.arg(key))
  AND (a.rank = 1 OR NOT EXISTS (SELECT 1 FROM list_alias u WHERE u.entity = a.entity AND u.alias_key = a.alias_key AND u.media_type = a.media_type AND u.rank > a.rank))
LIMIT 200;

-- The works or people a list says a name stands for, whether the library holds them or not.
-- name: ListListedStandingFor :many
SELECT DISTINCT a.name, a.provider, a.external_id FROM list_alias a
WHERE a.entity = sqlc.arg(entity) AND a.alias_key = sqlc.arg(alias_key) AND a.media_type IN (sqlc.arg(media_type), 'any')
  AND a.category_id IN (0, sqlc.arg(category_id))
  AND (a.rank = 1 OR NOT EXISTS (SELECT 1 FROM list_alias u WHERE u.entity = a.entity AND u.alias_key = a.alias_key AND u.media_type = a.media_type AND u.rank > a.rank))
ORDER BY a.name, a.provider, a.external_id LIMIT 20;

-- The merged view of every list: one line per name of one thing, whichever lists bring it.
-- name: ListMergedAliases :many
SELECT a.alias_key, CAST(MIN(a.id) AS INTEGER) AS first_id, a.media_type, a.entity, a.provider, a.external_id, a.part_ref,
  CAST(MAX(a.name) AS TEXT) AS name, CAST(MAX(a.alias) AS TEXT) AS alias, CAST(MAX(a.language) AS TEXT) AS language,
  CAST(MAX(a.kind) AS TEXT) AS kind, CAST(GROUP_CONCAT(DISTINCT a.list_id) AS TEXT) AS list_ids,
  CAST(MAX(CASE WHEN a.rank = 1 THEN a.id ELSE 0 END) AS INTEGER) AS own_id
FROM list_alias a
WHERE a.alias_key >= sqlc.arg(after_key)
  AND (CAST(sqlc.arg(search) AS TEXT) = '' OR instr(a.alias_key, CAST(sqlc.arg(search) AS TEXT)) > 0
    OR instr(a.name_key, CAST(sqlc.arg(search) AS TEXT)) > 0)
GROUP BY a.alias_key, a.media_type, a.entity, a.name_key, a.provider, a.external_id, a.part_ref
HAVING a.alias_key > sqlc.arg(after_key) OR MIN(a.id) > sqlc.arg(after_id)
ORDER BY a.alias_key, first_id LIMIT sqlc.arg(page);

-- The page's rows: one name of one thing whatever the media types and ids, the entries typed here first.
-- name: ListAliasRows :many
SELECT a.alias_key, CAST(MIN(a.id) AS INTEGER) AS first_id, CAST(MIN(CASE WHEN a.rank = 1 THEN 0 ELSE 1 END) AS INTEGER) AS behind,
  a.entity, a.part_ref, CAST(MAX(a.name) AS TEXT) AS name, CAST(MAX(a.alias) AS TEXT) AS alias, CAST(MAX(a.language) AS TEXT) AS language,
  CAST(MAX(a.kind) AS TEXT) AS kind, CAST(MAX(a.provider) AS TEXT) AS provider, CAST(MAX(a.external_id) AS TEXT) AS external_id,
  CAST(GROUP_CONCAT(DISTINCT a.media_type) AS TEXT) AS media_types, CAST(GROUP_CONCAT(DISTINCT a.list_id) AS TEXT) AS list_ids,
  CAST(COALESCE(GROUP_CONCAT(CASE WHEN a.rank = 1 THEN a.id END), '') AS TEXT) AS own_ids
FROM list_alias a
WHERE CAST(sqlc.arg(search) AS TEXT) = '' OR instr(a.alias_key, CAST(sqlc.arg(search) AS TEXT)) > 0
  OR instr(a.name_key, CAST(sqlc.arg(search) AS TEXT)) > 0
GROUP BY a.alias_key, a.entity, a.name_key, CASE WHEN a.name_key = '' THEN a.provider || ' ' || a.external_id ELSE '' END, a.part_ref
HAVING behind > CAST(sqlc.arg(after_behind) AS INTEGER)
  OR (behind = CAST(sqlc.arg(after_behind) AS INTEGER) AND (a.alias_key > sqlc.arg(after_key)
    OR (a.alias_key = sqlc.arg(after_key) AND first_id > CAST(sqlc.arg(after_id) AS INTEGER))))
ORDER BY behind, a.alias_key, first_id LIMIT sqlc.arg(page);

-- name: FindListAlias :one
SELECT id FROM list_alias WHERE list_id = ? AND alias_key = ? AND media_type = ? AND entity = ? AND name_key = ? AND provider = ?
  AND external_id = ? AND part_ref = ? LIMIT 1;

-- name: UpdateListAlias :execrows
UPDATE list_alias SET media_type = ?, entity = ?, name = ?, name_key = ?, provider = ?, external_id = ?, part_ref = ?,
  alias = ?, alias_key = ?, language = ?, kind = ?, confidence = ?
WHERE id = ? AND list_id = ?;

-- name: DeleteListAlias :execrows
DELETE FROM list_alias WHERE id = ? AND list_id = ?;

-- name: CountListAliases :one
SELECT CAST(COUNT(*) AS INTEGER) FROM list_alias WHERE list_id = ?;
