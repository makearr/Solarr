-- Subtitle tracks of a video file and the subtitles a person rejected.

-- name: DeleteSubtitleTracks :exec
DELETE FROM subtitle_track WHERE media_object_id = ?;

-- name: InsertSubtitleTrack :exec
INSERT INTO subtitle_track (media_object_id, ordinal, source, file_name, language, forced, hearing_impaired, format, sync_offset_ms, provider, score)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- What Solarr recorded of its own sidecars (offset, provider, score), so a probe that re-reads the sidecars does not forget it.
-- name: ListSubtitleKept :many
SELECT file_name, sync_offset_ms, provider, score FROM subtitle_track WHERE media_object_id = ? AND source = 'sidecar' AND (sync_offset_ms IS NOT NULL OR provider <> '');

-- name: ListWorkSubtitleTracks :many
SELECT t.media_object_id, t.ordinal, t.source, t.file_name, t.language, t.forced, t.hearing_impaired, t.format, t.sync_offset_ms, t.provider, t.score
FROM work_file f JOIN subtitle_track t ON t.media_object_id = f.media_object_id
WHERE f.work_id = ?
ORDER BY t.media_object_id, t.ordinal;

-- name: BlockSubtitle :exec
INSERT INTO subtitle_block (media_object_id, provider, subtitle_id, blocked_at) VALUES (?, ?, ?, ?)
ON CONFLICT (media_object_id, provider, subtitle_id) DO NOTHING;

-- name: ListBlockedSubtitles :many
SELECT media_object_id, provider, subtitle_id, blocked_at FROM subtitle_block WHERE media_object_id = ? ORDER BY blocked_at DESC, provider, subtitle_id;

-- Probed video files under some roots, by id after a cursor: what the missing-subtitles list and sweep walk.
-- name: ListVideoFilesInRoots :many
SELECT o.id AS media_object_id, f.work_id, w.canonical_title, CAST(COALESCE(w.year, 0) AS INTEGER) AS year, CAST(COALESCE((SELECT x.external_id FROM work_external_id x WHERE x.work_id = w.id AND x.provider = 'imdb' ORDER BY x.confidence DESC, x.external_id LIMIT 1), '') AS TEXT) AS imdb_id, CAST(COALESCE((SELECT x.external_id FROM work_external_id x WHERE x.work_id = w.id AND x.provider IN ('tmdb', 'tmdb:movie') ORDER BY x.provider, x.confidence DESC, x.external_id LIMIT 1), '') AS TEXT) AS tmdb_id, p.root_folder_id, p.rel_path
FROM media_object o
JOIN media_probe mp ON mp.media_object_id = o.id AND mp.probe_version >= sqlc.arg(min_version)
JOIN library_path p ON p.media_object_id = o.id AND p.is_primary = 1 AND p.missing_since IS NULL
JOIN work_file f ON f.media_object_id = o.id
JOIN work w ON w.id = f.work_id
WHERE o.id > sqlc.arg(after_id) AND o.height > 0 AND p.root_folder_id IN (SELECT value FROM json_each(sqlc.arg(root_ids)))
GROUP BY o.id
ORDER BY o.id
LIMIT sqlc.arg(page_size);

-- One probed video with its work, as the manual search and the fetch read it.
-- name: GetVideoFileOf :one
SELECT o.id AS media_object_id, f.work_id, w.canonical_title, CAST(COALESCE(w.year, 0) AS INTEGER) AS year, CAST(COALESCE((SELECT x.external_id FROM work_external_id x WHERE x.work_id = w.id AND x.provider = 'imdb' ORDER BY x.confidence DESC, x.external_id LIMIT 1), '') AS TEXT) AS imdb_id, CAST(COALESCE((SELECT x.external_id FROM work_external_id x WHERE x.work_id = w.id AND x.provider IN ('tmdb', 'tmdb:movie') ORDER BY x.provider, x.confidence DESC, x.external_id LIMIT 1), '') AS TEXT) AS tmdb_id, p.root_folder_id, p.rel_path
FROM media_object o
JOIN library_path p ON p.media_object_id = o.id AND p.is_primary = 1 AND p.missing_since IS NULL
JOIN work_file f ON f.media_object_id = o.id
JOIN work w ON w.id = f.work_id
WHERE o.id = sqlc.arg(media_object_id) AND o.height > 0
ORDER BY f.work_id
LIMIT 1;

-- name: ListSubtitleTracksOf :many
SELECT media_object_id, ordinal, source, file_name, language, forced, hearing_impaired, format, sync_offset_ms, provider, score
FROM subtitle_track WHERE media_object_id IN (SELECT value FROM json_each(sqlc.arg(object_ids)))
ORDER BY media_object_id, ordinal;

-- The per-language missing counters of a library are replaced as a set, so a language dropped from the profile stops showing.
-- name: DeleteSubtitleMissingCounters :exec
DELETE FROM counter WHERE scope = ? AND substr(metric, 1, 18) = 'subtitles_missing.';
