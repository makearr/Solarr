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
  CAST(COALESCE(a.sample_rate, 0) AS INTEGER) AS sample_rate, CAST(COALESCE(a.bit_depth, 0) AS INTEGER) AS bit_depth
FROM media_object o
JOIN library_path lp ON lp.media_object_id = o.id AND lp.is_primary = 1 AND lp.missing_since IS NULL
JOIN media_attributes a ON a.id = o.measured_attributes_id
WHERE o.kind = 'audio' AND o.id > sqlc.arg(after_id)
  AND lp.root_folder_id IN (SELECT value FROM json_each(sqlc.arg(root_folder_ids)))
  AND NOT EXISTS (SELECT 1 FROM audio_facts f WHERE f.media_object_id = o.id AND f.algo_version = sqlc.arg(algo_version) AND f.size_bytes = o.size_bytes)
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
    WHERE dif.media_object_id = f.media_object_id LIMIT 1), 0) AS INTEGER) AS known_ms
FROM audio_facts f
JOIN media_object o ON o.id = f.media_object_id AND o.size_bytes = f.size_bytes
JOIN library_path lp ON lp.media_object_id = f.media_object_id AND lp.is_primary = 1 AND lp.missing_since IS NULL
WHERE f.media_object_id > sqlc.arg(after_id) AND lp.root_folder_id IN (SELECT value FROM json_each(sqlc.arg(root_folder_ids)))
  AND (sqlc.arg(only_id) = 0 OR f.media_object_id = sqlc.arg(only_id))
ORDER BY f.media_object_id
LIMIT sqlc.arg(page_size);
