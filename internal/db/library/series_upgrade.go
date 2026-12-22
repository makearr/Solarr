package library

import (
	"context"
	"database/sql"
	"fmt"
)

// SeasonFile is one file behind an episode of a season; an episode an upgrade is replacing has two.
type SeasonFile struct {
	Ref       string
	Episode   int
	Monitored bool
	// Measured is false until the probe has read the video.
	Measured bool
	// AddedAt is when the file was attached to the episode.
	AddedAt int64
	// RelPath is the primary path of the file; only ItemFiles fills it.
	RelPath string
	File    EpisodeFile
}

// SeasonFiles lists every file of every episode of a season item, the incumbent (lowest media object id) first.
func (r SeriesReader) SeasonFiles(ctx context.Context, itemID int64) ([]SeasonFile, error) {
	rows, err := r.store.Read().QueryContext(ctx,
		`SELECT f.media_ref, p.monitored, f.added_at, mo.id, mo.size_bytes, COALESCE(ma.resolution, ''), COALESCE(ma.video_codec, ''), COALESCE(ma.hdr, ''),
       COALESCE(ma.audio_codec, ''), COALESCE(ma.audio_channels, ''), COALESCE(ma.subtitles, ''),
       COALESCE(mo.video_bitrate, 0), COALESCE(mo.duration_ms, 0), COALESCE(ma.container, ''),
       COALESCE(ma.languages, ''), COALESCE(ma.frame_rate, 0), COALESCE(mo.audio_bitrate, 0), COALESCE(ma.crf, 0),
       COALESCE(r.source, ''), COALESCE(r.release_group, ''), COALESCE(r.revision, 0), COALESCE(r.release_title, '')
FROM desired_item_file f
JOIN desired_item d ON d.id = f.desired_item_id
JOIN work_part p ON p.work_id = d.work_id AND p.media_ref = f.media_ref
JOIN media_object mo ON mo.id = f.media_object_id
LEFT JOIN media_attributes ma ON ma.id = mo.measured_attributes_id
LEFT JOIN media_object_release r ON r.media_object_id = mo.id
WHERE f.desired_item_id = ? AND f.role = 'primary' AND f.media_ref <> ''
ORDER BY f.media_ref, mo.id`, itemID)
	if err != nil {
		return nil, fmt.Errorf("library: season files: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var files []SeasonFile
	for rows.Next() {
		var found SeasonFile
		var subtitles, languages string
		var monitored int64
		if err := rows.Scan(&found.Ref, &monitored, &found.AddedAt, &found.File.MediaObjectID, &found.File.SizeBytes, &found.File.Resolution, &found.File.VideoCodec,
			&found.File.HDR, &found.File.AudioCodec, &found.File.AudioChannels, &subtitles, &found.File.VideoBitrate, &found.File.DurationMs,
			&found.File.Container, &languages, &found.File.FrameRate, &found.File.AudioBitrate, &found.File.CRF,
			&found.File.ReleaseSource, &found.File.ReleaseGroup, &found.File.Revision, &found.File.ReleaseTitle); err != nil {
			return nil, fmt.Errorf("library: scan season file: %w", err)
		}
		found.Monitored = monitored == 1
		found.Measured = found.File.VideoCodec != ""
		_, found.Episode = parseSeriesRef(found.Ref)
		found.File.Subtitles = jsonStrings(nullString(subtitles))
		found.File.Languages = jsonStrings(nullString(languages))
		files = append(files, found)
	}
	return files, rows.Err()
}

// TVCutoffPage is CutoffPageOf for TV: the season items of series.
func (d Desired) TVCutoffPage(ctx context.Context, afterID, limit int64) ([]CutoffItem, error) {
	return d.CutoffPageOf(ctx, "tv", afterID, limit)
}

// CutoffPageOf pages through the monitored COMPLETE, UPGRADABLE and PARTIAL items of the works of one media type by id.
func (d Desired) CutoffPageOf(ctx context.Context, mediaType string, afterID, limit int64) ([]CutoffItem, error) {
	rows, err := d.store.Read().QueryContext(ctx,
		`SELECT id, work_id, category_id, profile_id, state, present_count FROM desired_item
WHERE monitored = 1 AND satisfaction_kind = 'SET' AND state IN ('COMPLETE', 'UPGRADABLE', 'PARTIAL') AND id > ?
  AND EXISTS (SELECT 1 FROM work w WHERE w.id = desired_item.work_id AND w.media_type = ?)
ORDER BY id LIMIT ?`, afterID, mediaType, limit)
	if err != nil {
		return nil, fmt.Errorf("library: tv cutoff page: %w", err)
	}
	return scanCutoffItems(rows)
}

// CutoffItemsOfWork is the monitored COMPLETE, UPGRADABLE and PARTIAL items of one work after afterID, from its index
// rather than a walk over the whole media type.
func (d Desired) CutoffItemsOfWork(ctx context.Context, workID, afterID int64) ([]CutoffItem, error) {
	rows, err := d.store.Read().QueryContext(ctx,
		`SELECT id, work_id, category_id, profile_id, state, present_count FROM desired_item
WHERE work_id = ? AND monitored = 1 AND satisfaction_kind = 'SET' AND state IN ('COMPLETE', 'UPGRADABLE', 'PARTIAL') AND id > ?
ORDER BY id`, workID, afterID)
	if err != nil {
		return nil, fmt.Errorf("library: cutoff items of work %d: %w", workID, err)
	}
	return scanCutoffItems(rows)
}

func scanCutoffItems(rows *sql.Rows) ([]CutoffItem, error) {
	defer func() { _ = rows.Close() }()
	var items []CutoffItem
	for rows.Next() {
		var item CutoffItem
		if err := rows.Scan(&item.ID, &item.WorkID, &item.CategoryID, &item.ProfileID, &item.State, &item.PresentCount); err != nil {
			return nil, fmt.Errorf("library: scan cutoff item: %w", err)
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// ItemFiles lists every primary file of a work's one wanted item (a movie's), the incumbent (lowest media object id)
// first, with what the probe measured; Monitored is the item's own flag, Ref empty.
func (r SeriesReader) ItemFiles(ctx context.Context, itemID int64) ([]SeasonFile, error) {
	rows, err := r.store.Read().QueryContext(ctx,
		`SELECT d.monitored, f.added_at, mo.id, mo.size_bytes, COALESCE(ma.resolution, ''), COALESCE(ma.video_codec, ''), COALESCE(ma.hdr, ''),
       COALESCE(ma.audio_codec, ''), COALESCE(ma.audio_channels, ''), COALESCE(ma.subtitles, ''),
       COALESCE(mo.video_bitrate, 0), COALESCE(mo.duration_ms, 0), COALESCE(ma.container, ''),
       COALESCE(ma.languages, ''), COALESCE(ma.frame_rate, 0), COALESCE(mo.audio_bitrate, 0), COALESCE(ma.crf, 0),
       COALESCE((SELECT rel_path FROM library_path WHERE media_object_id = mo.id ORDER BY is_primary DESC, id LIMIT 1), ''),
       COALESCE(r.source, ''), COALESCE(r.release_group, ''), COALESCE(r.revision, 0), COALESCE(r.release_title, '')
FROM desired_item_file f
JOIN desired_item d ON d.id = f.desired_item_id
JOIN media_object mo ON mo.id = f.media_object_id
LEFT JOIN media_attributes ma ON ma.id = mo.measured_attributes_id
LEFT JOIN media_object_release r ON r.media_object_id = mo.id
WHERE f.desired_item_id = ? AND f.role = 'primary' AND f.media_ref = ''
ORDER BY mo.id`, itemID)
	if err != nil {
		return nil, fmt.Errorf("library: item files: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var files []SeasonFile
	for rows.Next() {
		var found SeasonFile
		var subtitles, languages string
		var monitored int64
		if err := rows.Scan(&monitored, &found.AddedAt, &found.File.MediaObjectID, &found.File.SizeBytes, &found.File.Resolution, &found.File.VideoCodec,
			&found.File.HDR, &found.File.AudioCodec, &found.File.AudioChannels, &subtitles, &found.File.VideoBitrate, &found.File.DurationMs,
			&found.File.Container, &languages, &found.File.FrameRate, &found.File.AudioBitrate, &found.File.CRF, &found.RelPath,
			&found.File.ReleaseSource, &found.File.ReleaseGroup, &found.File.Revision, &found.File.ReleaseTitle); err != nil {
			return nil, fmt.Errorf("library: scan item file: %w", err)
		}
		found.Monitored = monitored == 1
		found.Measured = found.File.VideoCodec != ""
		found.File.Subtitles = jsonStrings(nullString(subtitles))
		found.File.Languages = jsonStrings(nullString(languages))
		files = append(files, found)
	}
	return files, rows.Err()
}
