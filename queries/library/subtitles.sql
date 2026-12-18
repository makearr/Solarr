-- Subtitle tracks of a video file and the subtitles a person rejected.

-- name: DeleteSubtitleTracks :exec
DELETE FROM subtitle_track WHERE media_object_id = ?;

-- name: InsertSubtitleTrack :exec
INSERT INTO subtitle_track (media_object_id, ordinal, source, file_name, language, forced, hearing_impaired, format)
VALUES (?, ?, ?, ?, ?, ?, ?, ?);

-- name: ListWorkSubtitleTracks :many
SELECT t.media_object_id, t.ordinal, t.source, t.file_name, t.language, t.forced, t.hearing_impaired, t.format
FROM work_file f JOIN subtitle_track t ON t.media_object_id = f.media_object_id
WHERE f.work_id = ?
ORDER BY t.media_object_id, t.ordinal;

-- name: BlockSubtitle :exec
INSERT INTO subtitle_block (media_object_id, provider, subtitle_id, blocked_at) VALUES (?, ?, ?, ?)
ON CONFLICT (media_object_id, provider, subtitle_id) DO NOTHING;

-- name: ListBlockedSubtitles :many
SELECT media_object_id, provider, subtitle_id, blocked_at FROM subtitle_block WHERE media_object_id = ? ORDER BY blocked_at DESC, provider, subtitle_id;
