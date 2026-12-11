-- The ids a user's image picker asks the providers with.
-- name: GetWorkReleaseGroupMBID :one
SELECT CAST(COALESCE(MIN(external_id), '') AS TEXT) AS release_group_mbid
FROM work_external_id WHERE work_id = ? AND provider = 'musicbrainz:release-group';

-- name: ListWorkReleaseMBIDs :many
SELECT x.external_id FROM edition e
JOIN edition_external_id x ON x.edition_id = e.id AND x.provider = 'musicbrainz:release'
WHERE e.work_id = ? AND e.kind != 'unknown'
ORDER BY e.id LIMIT 6;

-- name: GetPersonArtistMBID :one
SELECT CAST(COALESCE(MIN(external_id), '') AS TEXT) AS artist_mbid
FROM person_external_id WHERE person_id = ? AND provider = 'musicbrainz:artist';

-- name: GetWorkBarcode :one
SELECT CAST(COALESCE(MIN(barcode), '') AS TEXT) AS barcode
FROM edition WHERE work_id = ? AND kind != 'unknown' AND barcode IS NOT NULL AND barcode != '';

-- The works and people whose recorded picture came from an address, to make again when its crop changes.
-- name: ListArtworkSubjectsBySource :many
SELECT subject_type, subject_id FROM artwork WHERE source_url = ? AND cache_key <> '' ORDER BY subject_type, subject_id;

-- A person's picture address as a provider named it, kept in fields_json.
-- name: GetPersonImageURL :one
SELECT CAST(COALESCE(json_extract(fields_json, '$.image_url'), '') AS TEXT) AS image_url FROM person WHERE id = ?;

-- The pictures providers listed for a person (a JSON array of addresses; empty when none).
-- name: GetPersonImageList :one
SELECT CAST(COALESCE(json_extract(fields_json, '$.images'), '[]') AS TEXT) AS images FROM person WHERE id = ?;

-- A work's provider pictures, a person's own choice first.
-- name: ListWorkImageFields :many
SELECT value FROM work_field WHERE work_id = ? AND field = 'images'
ORDER BY CASE provider WHEN '__manual__' THEN 0 WHEN 'skyhook' THEN 1 WHEN 'tvmaze' THEN 2 ELSE 3 END, provider;

-- The credited people of music works that have a picture address and none recorded yet, lowest id first.
-- name: ListMusicPeopleWithUnfetchedImage :many
SELECT p.id, CAST(json_extract(p.fields_json, '$.image_url') AS TEXT) AS image_url
FROM person p
WHERE p.id > sqlc.arg(after_id) AND COALESCE(json_extract(p.fields_json, '$.image_url'), '') <> ''
  AND NOT EXISTS (SELECT 1 FROM artwork a WHERE a.subject_type = 'person' AND a.subject_id = p.id AND a.kind = 'cover')
  AND EXISTS (SELECT 1 FROM credit c JOIN work w ON w.id = c.work_id WHERE c.person_id = p.id AND w.media_type = 'music')
ORDER BY p.id LIMIT sqlc.arg(page_size);

-- name: SetPersonImageAddress :exec
UPDATE person SET fields_json = json_set(COALESCE(fields_json, '{}'), '$.image_url', sqlc.arg(image_url))
WHERE id = sqlc.arg(id) AND COALESCE(json_extract(COALESCE(fields_json, '{}'), '$.image_url'), '') = '';
