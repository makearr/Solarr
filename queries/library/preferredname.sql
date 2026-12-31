-- Albums with files under these roots not asked for this style yet, with the album's and its artist's MusicBrainz ids.
-- name: ListWorksToAskNames :many
SELECT w.id AS work_id, w.canonical_title,
  CAST((SELECT x.external_id FROM work_external_id x WHERE x.work_id = w.id AND x.provider = sqlc.arg(group_provider)
    ORDER BY x.confidence DESC, x.external_id LIMIT 1) AS TEXT) AS release_group,
  CAST(COALESCE((SELECT px.external_id FROM credit c JOIN person_external_id px ON px.person_id = c.person_id
    WHERE c.work_id = w.id AND c.role = sqlc.arg(artist_role) AND px.provider = sqlc.arg(artist_provider)
    ORDER BY c.ord, c.person_id, px.external_id LIMIT 1), '') AS TEXT) AS artist_id
FROM work w
WHERE w.id > sqlc.arg(after_id)
  AND EXISTS (SELECT 1 FROM work_file wf JOIN library_path lp ON lp.media_object_id = wf.media_object_id
    WHERE wf.work_id = w.id AND lp.missing_since IS NULL
      AND lp.root_folder_id IN (SELECT value FROM json_each(sqlc.arg(root_folder_ids))))
  AND EXISTS (SELECT 1 FROM work_external_id x WHERE x.work_id = w.id AND x.provider = sqlc.arg(group_provider))
  AND NOT EXISTS (SELECT 1 FROM preferred_name_asked a WHERE a.work_id = w.id AND a.style = sqlc.arg(style))
ORDER BY w.id LIMIT sqlc.arg(page_size);

-- name: DeletePreferredNames :exec
DELETE FROM preferred_name WHERE work_id = ? AND style = ?;

-- name: CreatePreferredName :exec
INSERT OR REPLACE INTO preferred_name (work_id, style, kind, recording, name) VALUES (?, ?, ?, ?, ?);

-- name: SetPreferredNamesAsked :exec
INSERT INTO preferred_name_asked (work_id, style, asked_at) VALUES (?, ?, ?)
ON CONFLICT (work_id, style) DO UPDATE SET asked_at = excluded.asked_at;

-- name: ListPreferredNames :many
SELECT kind, recording, name FROM preferred_name WHERE work_id = ? AND style = ? ORDER BY kind, recording;

-- Artists not asked for this style yet: those followed, and those credited on an album with a file under these roots.
-- name: ListPeopleToName :many
SELECT p.id, p.name, CAST(x.external_id AS TEXT) AS artist_id
FROM person p
JOIN person_external_id x ON x.person_id = p.id AND x.provider = sqlc.arg(artist_provider)
WHERE p.id > sqlc.arg(after_id) AND p.name_locked = 0
  AND NOT EXISTS (SELECT 1 FROM person_name_style s WHERE s.person_id = p.id AND s.style = sqlc.arg(style))
  AND (p.monitored = 1 OR EXISTS (SELECT 1 FROM credit c
    JOIN work_file wf ON wf.work_id = c.work_id JOIN library_path lp ON lp.media_object_id = wf.media_object_id
    WHERE c.person_id = p.id AND c.role = sqlc.arg(artist_role) AND lp.missing_since IS NULL
      AND lp.root_folder_id IN (SELECT value FROM json_each(sqlc.arg(root_folder_ids)))))
ORDER BY p.id LIMIT sqlc.arg(page_size);

-- name: SetPersonNameStyle :exec
INSERT OR REPLACE INTO person_name_style (person_id, style, name) VALUES (?, ?, ?);

-- One batch of people whose shown name is not the style's yet; one not asked for this style shows their own name
-- meanwhile, never another style's, and a name typed by hand is left alone.
-- name: ListPeopleToShow :many
SELECT p.id, CAST(COALESCE(s.name, '') AS TEXT) AS styled
FROM person p
LEFT JOIN person_name_style s ON s.person_id = p.id AND s.style = sqlc.arg(style)
WHERE p.name_locked = 0 AND p.id > sqlc.arg(after_id) AND (s.person_id IS NOT NULL OR p.shown_name IS NOT NULL)
  AND COALESCE(p.shown_name, p.name) <> COALESCE(NULLIF(s.name, ''), p.name)
ORDER BY p.id LIMIT sqlc.arg(page_size);

-- name: ShowPersonAs :exec
UPDATE person SET shown_name = NULLIF(NULLIF(CAST(sqlc.arg(shown) AS TEXT), ''), name) WHERE id = sqlc.arg(id);

-- name: ShowOriginalNames :execrows
UPDATE person SET shown_name = NULL
WHERE id IN (SELECT p.id FROM person p WHERE p.shown_name IS NOT NULL LIMIT sqlc.arg(page_size));
