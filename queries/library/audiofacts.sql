-- name: UpsertAudioFacts :exec
INSERT INTO audio_facts (media_object_id, algo_version, size_bytes, measured_at, container_ms, lossless, dsd, decoded, decoded_ms, silence_ms, decode_errors, lossy_origin, slices_json, flac_md5)
VALUES (sqlc.arg(media_object_id), sqlc.arg(algo_version), sqlc.arg(size_bytes), sqlc.arg(measured_at), sqlc.arg(container_ms), sqlc.arg(lossless), sqlc.arg(dsd), sqlc.arg(decoded), sqlc.arg(decoded_ms), sqlc.arg(silence_ms), sqlc.arg(decode_errors), sqlc.arg(lossy_origin), sqlc.arg(slices_json), sqlc.arg(flac_md5))
ON CONFLICT (media_object_id) DO UPDATE SET algo_version = excluded.algo_version, size_bytes = excluded.size_bytes, measured_at = excluded.measured_at, container_ms = excluded.container_ms, lossless = excluded.lossless, dsd = excluded.dsd, decoded = excluded.decoded, decoded_ms = excluded.decoded_ms, silence_ms = excluded.silence_ms, decode_errors = excluded.decode_errors, lossy_origin = excluded.lossy_origin, slices_json = excluded.slices_json, flac_md5 = excluded.flac_md5;

-- A tag write changes a file's size and not its audio, so the measurement follows it.
-- name: ResizeAudioFacts :exec
UPDATE audio_facts SET size_bytes = ? WHERE media_object_id = ?;

-- Probed audio files of the roots never measured, or measured at another size or by an older measuring.
-- name: ListAudioWithoutFacts :many
SELECT o.id, o.size_bytes, lp.root_folder_id, lp.rel_path,
  CAST(COALESCE(o.duration_ms, 0) AS INTEGER) AS duration_ms, CAST(COALESCE(a.audio_codec, '') AS TEXT) AS audio_codec,
  CAST(COALESCE(a.sample_rate, 0) AS INTEGER) AS sample_rate, CAST(COALESCE(a.bit_depth, 0) AS INTEGER) AS bit_depth,
  CAST(EXISTS (SELECT 1 FROM audio_facts f WHERE f.media_object_id = o.id AND f.algo_version = sqlc.arg(algo_version) AND f.size_bytes = o.size_bytes) AS INTEGER) AS measured
FROM media_object o
JOIN library_path lp ON lp.media_object_id = o.id AND lp.is_primary = 1 AND lp.missing_since IS NULL
JOIN media_attributes a ON a.id = o.measured_attributes_id
WHERE o.kind = 'audio' AND o.id > sqlc.arg(after_id)
  AND lp.root_folder_id IN (SELECT value FROM json_each(sqlc.arg(root_folder_ids)))
  AND (NOT EXISTS (SELECT 1 FROM audio_facts f WHERE f.media_object_id = o.id AND f.algo_version = sqlc.arg(algo_version) AND f.size_bytes = o.size_bytes)
    OR NOT EXISTS (SELECT 1 FROM tag_facts t WHERE t.media_object_id = o.id))
ORDER BY o.id
LIMIT sqlc.arg(page_size);

-- The measured files of the roots with what a check needs to name and judge them; known_ms is the length the providers
-- give the track, 0 when they give none.
-- name: ListAudioFacts :many
SELECT f.media_object_id, f.algo_version, f.size_bytes, f.measured_at, f.container_ms, f.lossless, f.dsd, f.decoded, f.decoded_ms, f.silence_ms, f.decode_errors, f.lossy_origin, f.slices_json, f.flac_md5,
  lp.root_folder_id, lp.rel_path,
  CAST(COALESCE((SELECT wf.work_id FROM work_file wf WHERE wf.media_object_id = f.media_object_id ORDER BY wf.work_id LIMIT 1), 0) AS INTEGER) AS work_id,
  CAST(EXISTS (SELECT 1 FROM tag_writeback tw WHERE tw.media_object_id = f.media_object_id AND tw.error = sqlc.arg(tag_failure)) AS INTEGER) AS tag_audio_changed,
  CAST(COALESCE((SELECT wp.runtime_ms FROM desired_item_file dif JOIN desired_item di ON di.id = dif.desired_item_id
    JOIN work_part wp ON wp.work_id = di.work_id AND wp.media_ref = dif.media_ref
    WHERE dif.media_object_id = f.media_object_id LIMIT 1), 0) AS INTEGER) AS known_ms,
  CAST(COALESCE(t.missing, '') AS TEXT) AS tags_missing,
  -- 1 when the file names a release group and the music work it sits in is known by others only.
  CAST(COALESCE(t.release_group_mbid, '') <> ''
    AND EXISTS (SELECT 1 FROM work_file wf JOIN work_external_id x ON x.work_id = wf.work_id AND x.provider = sqlc.arg(group_provider)
      WHERE wf.media_object_id = f.media_object_id)
    AND NOT EXISTS (SELECT 1 FROM work_file wf JOIN work_external_id x ON x.work_id = wf.work_id AND x.provider = sqlc.arg(group_provider)
      WHERE wf.media_object_id = f.media_object_id AND x.external_id = t.release_group_mbid) AS INTEGER) AS other_release_group
FROM audio_facts f
LEFT JOIN tag_facts t ON t.media_object_id = f.media_object_id
JOIN media_object o ON o.id = f.media_object_id AND o.size_bytes = f.size_bytes
JOIN library_path lp ON lp.media_object_id = f.media_object_id AND lp.is_primary = 1 AND lp.missing_since IS NULL
WHERE f.media_object_id > sqlc.arg(after_id) AND lp.root_folder_id IN (SELECT value FROM json_each(sqlc.arg(root_folder_ids)))
  AND (sqlc.arg(only_id) = 0 OR f.media_object_id = sqlc.arg(only_id))
ORDER BY f.media_object_id
LIMIT sqlc.arg(page_size);

-- name: UpsertTagFacts :exec
INSERT INTO tag_facts (media_object_id, album_key, album_artist_key, missing, release_group_mbid)
VALUES (sqlc.arg(media_object_id), sqlc.arg(album_key), sqlc.arg(album_artist_key), sqlc.arg(missing), sqlc.arg(release_group_mbid))
ON CONFLICT (media_object_id) DO UPDATE SET album_key = excluded.album_key, album_artist_key = excluded.album_artist_key,
  missing = excluded.missing, release_group_mbid = excluded.release_group_mbid;

-- name: DeleteTagFacts :exec
DELETE FROM tag_facts WHERE media_object_id = ?;

-- A path whose modification time moved was written by somebody: an edit inside the tag padding keeps the size.
-- name: DeleteTagFactsOfRewrittenPath :exec
DELETE FROM tag_facts WHERE media_object_id IN (
  SELECT lp.media_object_id FROM library_path lp
  WHERE lp.root_folder_id = sqlc.arg(root_folder_id) AND lp.rel_path = sqlc.arg(rel_path) AND lp.mtime_ns <> sqlc.arg(mtime_ns));

-- The music albums with a file on the roots, by id, with what the checks of a whole album read.
-- name: ListAlbumSubjects :many
SELECT w.id AS work_id, w.canonical_title, CAST(MIN(lp.root_folder_id) AS INTEGER) AS root_folder_id,
  CAST(COALESCE(w.year, (SELECT e.year FROM edition e WHERE e.work_id = w.id AND e.year IS NOT NULL ORDER BY e.id LIMIT 1), 0) AS INTEGER) AS year,
  CAST(EXISTS (SELECT 1 FROM work_part p WHERE p.work_id = w.id) AS INTEGER) AS has_tracks,
  CAST(EXISTS (SELECT 1 FROM artwork a WHERE a.subject_type = 'work' AND a.subject_id = w.id AND a.kind = 'cover') AS INTEGER) AS has_cover,
  CAST(COUNT(DISTINCT NULLIF(t.album_key, '')) AS INTEGER) AS albums,
  CAST(COUNT(DISTINCT NULLIF(t.album_artist_key, '')) AS INTEGER) AS album_artists
FROM work w
JOIN work_file wf ON wf.work_id = w.id
JOIN library_path lp ON lp.media_object_id = wf.media_object_id AND lp.is_primary = 1 AND lp.missing_since IS NULL
JOIN media_object o ON o.id = wf.media_object_id AND o.kind = 'audio'
LEFT JOIN tag_facts t ON t.media_object_id = wf.media_object_id
WHERE w.media_type = 'music' AND w.id > sqlc.arg(after_id)
  AND (sqlc.arg(only_id) = 0 OR w.id = sqlc.arg(only_id))
  AND lp.root_folder_id IN (SELECT value FROM json_each(sqlc.arg(root_folder_ids)))
GROUP BY w.id
ORDER BY w.id
LIMIT sqlc.arg(page_size);
