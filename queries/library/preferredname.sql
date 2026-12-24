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
