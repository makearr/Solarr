package library

import (
	"context"
	"fmt"
)

// EpisodeFile is the file behind an episode and what the probe measured of it; a field the probe has not read is empty.
type EpisodeFile struct {
	MediaObjectID               int64
	SizeBytes                   int64
	Resolution, VideoCodec, HDR string
	AudioCodec, AudioChannels   string
	Subtitles                   []string
	VideoBitrate, DurationMs    int64
	Container                   string
	// Languages are the audio languages the probe read; FrameRate and AudioBitrate (bit/s) are what it measured.
	Languages    []string
	FrameRate    float64
	AudioBitrate int64
	// CRF is the constant rate factor the encoder states; 0 when the file states none.
	CRF float64
	// ColourDepth is the picture's bits per colour (0 unstated) and Chapters the chapter marks it carries (-1 never probed).
	ColourDepth, Chapters int64
	// RelPath is the file's primary library path; its name is the only evidence of the source (WEB-DL, Blu-ray) a probe cannot measure.
	RelPath string
	// ReleaseSource, ReleaseGroup and Revision are what was known of the release the file came in (QUAL-1); Revision is 0
	// for a file that has no record, a scanned one.
	ReleaseSource, ReleaseGroup string
	Revision                    int64
	// ReleaseTitle is the release name of that record, the one thing a score by name can read of an owned file.
	ReleaseTitle string
}

// ReleaseKnown says the file's source, group and revision were recorded when it was grabbed.
func (f EpisodeFile) ReleaseKnown() bool { return f.Revision > 0 }

// episodeFiles maps each covered episode (by media_ref) to its first file.
func (r SeriesReader) episodeFiles(ctx context.Context, workID int64) (map[string]*EpisodeFile, error) {
	rows, err := r.store.Read().QueryContext(ctx,
		`SELECT f.media_ref, mo.id, mo.size_bytes, COALESCE(ma.resolution, ''), COALESCE(ma.video_codec, ''), COALESCE(ma.hdr, ''),
       COALESCE(ma.audio_codec, ''), COALESCE(ma.audio_channels, ''), COALESCE(ma.subtitles, ''),
       COALESCE(mo.video_bitrate, 0), COALESCE(mo.duration_ms, 0), COALESCE(ma.container, ''),
       COALESCE(ma.languages, ''), COALESCE(ma.frame_rate, 0), COALESCE(mo.audio_bitrate, 0), COALESCE(ma.crf, 0), COALESCE(ma.colour_depth, 0), COALESCE(ma.chapter_count, -1),
       COALESCE(lp.rel_path, ''), COALESCE(r.source, ''), COALESCE(r.release_group, ''), COALESCE(r.revision, 0), COALESCE(r.release_title, '')
FROM desired_item_file f
JOIN desired_item d ON d.id = f.desired_item_id
JOIN media_object mo ON mo.id = f.media_object_id
LEFT JOIN media_attributes ma ON ma.id = mo.measured_attributes_id
LEFT JOIN media_object_release r ON r.media_object_id = mo.id
LEFT JOIN library_path lp ON lp.media_object_id = mo.id
WHERE d.work_id = ? AND f.role = 'primary' AND f.media_ref <> ''
ORDER BY f.media_ref, mo.id, lp.missing_since IS NOT NULL, lp.is_primary DESC, lp.id`, workID)
	if err != nil {
		return nil, fmt.Errorf("library: episode files: %w", err)
	}
	defer func() { _ = rows.Close() }()
	files := map[string]*EpisodeFile{}
	for rows.Next() {
		var ref, subtitles, languages string
		var file EpisodeFile
		if err := rows.Scan(&ref, &file.MediaObjectID, &file.SizeBytes, &file.Resolution, &file.VideoCodec, &file.HDR,
			&file.AudioCodec, &file.AudioChannels, &subtitles, &file.VideoBitrate, &file.DurationMs, &file.Container,
			&languages, &file.FrameRate, &file.AudioBitrate, &file.CRF, &file.ColourDepth, &file.Chapters, &file.RelPath,
			&file.ReleaseSource, &file.ReleaseGroup, &file.Revision, &file.ReleaseTitle); err != nil {
			return nil, fmt.Errorf("library: scan episode file: %w", err)
		}
		file.Subtitles = jsonStrings(nullString(subtitles))
		file.Languages = jsonStrings(nullString(languages))
		if _, have := files[ref]; !have {
			files[ref] = &file
		}
	}
	return files, rows.Err()
}
