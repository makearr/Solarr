-- Who made a work's recordings (recording_credit), asked of the provider once per release.

-- The works with a file under the roots whose release has not been asked for its credits, by id. The release is
-- the one the tag writer names: the default edition's, else the first.
-- name: ListWorksToAskCredits :many
SELECT w.id AS work_id, CAST((SELECT ee.external_id FROM edition e
    JOIN edition_external_id ee ON ee.edition_id = e.id AND ee.provider = sqlc.arg(edition_provider)
    WHERE e.work_id = w.id ORDER BY e.is_default DESC, e.id, ee.confidence DESC LIMIT 1) AS TEXT) AS release_id,
  CAST(COALESCE((SELECT group_concat(t.name, '; ') FROM tag_assignment ta JOIN tag t ON t.id = ta.tag_id
    WHERE ta.subject_type = 'work' AND ta.subject_id = w.id), '') AS TEXT) AS genres
FROM work w
WHERE w.id > sqlc.arg(after_id)
  AND EXISTS (SELECT 1 FROM work_file wf JOIN library_path lp ON lp.media_object_id = wf.media_object_id
    WHERE wf.work_id = w.id AND lp.missing_since IS NULL
      AND lp.root_folder_id IN (SELECT value FROM json_each(sqlc.arg(root_folder_ids))))
  AND EXISTS (SELECT 1 FROM edition e
    JOIN edition_external_id ee ON ee.edition_id = e.id AND ee.provider = sqlc.arg(edition_provider)
    WHERE e.work_id = w.id)
  AND NOT EXISTS (SELECT 1 FROM recording_credit_asked a WHERE a.work_id = w.id AND a.release_id = (SELECT ee.external_id FROM edition e
    JOIN edition_external_id ee ON ee.edition_id = e.id AND ee.provider = sqlc.arg(edition_provider)
    WHERE e.work_id = w.id ORDER BY e.is_default DESC, e.id, ee.confidence DESC LIMIT 1))
ORDER BY w.id LIMIT sqlc.arg(page_size);

-- name: DeleteRecordingCredits :exec
DELETE FROM recording_credit WHERE work_id = ?;

-- name: CreateRecordingCredit :exec
INSERT OR IGNORE INTO recording_credit (work_id, recording, role, name, artist_id, position, sort_name) VALUES (?, ?, ?, ?, ?, ?, ?);

-- name: SetRecordingCreditAsked :exec
INSERT INTO recording_credit_asked (work_id, release_id, asked_at) VALUES (?, ?, ?)
ON CONFLICT (work_id) DO UPDATE SET release_id = excluded.release_id, asked_at = excluded.asked_at;

-- A recording's credits and the whole release's, in the provider's order.
-- name: ListRecordingCredits :many
SELECT DISTINCT role, name, artist_id, position, sort_name FROM recording_credit
WHERE work_id = ? AND recording IN ('', sqlc.arg(recording)) ORDER BY role, position;

-- name: DeleteRecordingWorks :exec
DELETE FROM recording_work WHERE work_id = ?;

-- name: CreateRecordingWork :exec
INSERT OR IGNORE INTO recording_work (work_id, recording, mb_work_id, composition, movement, movement_number, movement_total) VALUES (?, ?, ?, ?, ?, ?, ?);

-- name: ListRecordingWorks :many
SELECT recording, mb_work_id, composition, movement, movement_number, movement_total FROM recording_work WHERE work_id = ? ORDER BY recording;

-- A work's genres of every source, '; ' separated: what decides whether it is classical.
-- name: GetWorkGenreNames :one
SELECT CAST(COALESCE(group_concat(t.name, '; '), '') AS TEXT) AS genres
FROM tag_assignment ta JOIN tag t ON t.id = ta.tag_id
WHERE ta.subject_type = 'work' AND ta.subject_id = sqlc.arg(work_id);
