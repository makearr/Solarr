-- Releases MusicBrainz lacks. 'catalogue:album' must match music.ProviderCatalogueAlbum.

-- name: GetFollowCatalogueSince :one
SELECT since FROM follow_catalogue_since WHERE subscription_id = ?;

-- name: DeleteFollowCatalogueSince :exec
DELETE FROM follow_catalogue_since WHERE subscription_id = ?;

-- A person's works held from the other catalogue that MusicBrainz has not been seen to hold, with what proves one the same.
-- name: ListCatalogueWorksOfPerson :many
SELECT w.id AS work_id, w.canonical_title AS title, CAST(COALESCE(w.subtype, '') AS TEXT) AS primary_type, CAST(COALESCE(w.year, 0) AS INTEGER) AS year,
       CAST(COALESCE((SELECT MAX(e.barcode) FROM edition e WHERE e.work_id = w.id), '') AS TEXT) AS barcode,
       CAST((SELECT COUNT(*) FROM work_part p WHERE p.work_id = w.id) AS INTEGER) AS tracks
FROM credit c
JOIN work w ON w.id = c.work_id
JOIN work_external_id x ON x.work_id = w.id AND x.provider = 'catalogue:album'
WHERE c.person_id = ? AND c.part_id = 0
  AND NOT EXISTS (SELECT 1 FROM work_external_id m WHERE m.work_id = w.id AND m.provider = 'musicbrainz:release-group')
GROUP BY w.id
ORDER BY w.id;

-- The catalogue releases held of an artist by name, so a folder of one can be matched to it.
-- name: ListCatalogueAlbumsByArtist :many
SELECT DISTINCT x.external_id
FROM person p
JOIN credit c ON c.person_id = p.id AND c.part_id = 0
JOIN work_external_id x ON x.work_id = c.work_id AND x.provider = 'catalogue:album'
WHERE p.name = sqlc.arg(artist) COLLATE NOCASE
ORDER BY x.external_id LIMIT 20;
