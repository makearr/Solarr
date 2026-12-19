package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// SubtitleTrack is one subtitle of a video file: an embedded stream or a sidecar file.
type SubtitleTrack struct {
	// Sidecar is true for a file beside the video; FileName is then its own name.
	Sidecar         bool
	FileName        string
	Language        string
	Forced          bool
	HearingImpaired bool
	Format          string
	// SyncOffsetMs is how far a downloaded sidecar was moved to meet the audio; nil when its timing was never measured.
	SyncOffsetMs *int64
	// Provider and Score say a sidecar was downloaded by Solarr and how well it scored; Provider is empty for a person's own file or an embedded stream.
	Provider string
	Score    int
}

// SubtitleFile is one file of a work with the subtitles it has and where it is.
type SubtitleFile struct {
	MediaObjectID int64
	RootFolderID  int64
	RelPath       string
	Tracks        []SubtitleTrack
}

// Subtitles is the library's record of the subtitles its video files have, and of those a person rejected.
type Subtitles struct{ store *store.Store }

// NewSubtitles builds it over an open library store.
func NewSubtitles(opened *store.Store) Subtitles { return Subtitles{store: opened} }

// ReplaceTracks makes tracks the whole list of one file's subtitles, in one small write.
func (s Subtitles) ReplaceTracks(ctx context.Context, mediaObjectID int64, tracks []SubtitleTrack) error {
	return s.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		kept, err := queries.ListSubtitleKept(ctx, mediaObjectID)
		if err != nil {
			return fmt.Errorf("library: read kept subtitle marks: %w", err)
		}
		if err := queries.DeleteSubtitleTracks(ctx, mediaObjectID); err != nil {
			return fmt.Errorf("library: forget subtitle tracks: %w", err)
		}
		for ordinal, track := range tracks {
			source := "embedded"
			if track.Sidecar {
				source = "sidecar"
			}
			offset, provider, score := track.SyncOffsetMs, track.Provider, int64(track.Score)
			if track.Sidecar && provider == "" {
				for _, mark := range kept {
					if mark.FileName == track.FileName {
						provider, score = mark.Provider, mark.Score
						if offset == nil {
							offset = nullOffset(mark.SyncOffsetMs)
						}
					}
				}
			}
			var syncOffset sql.NullInt64
			if offset != nil {
				syncOffset = sql.NullInt64{Int64: *offset, Valid: true}
			}
			if err := queries.InsertSubtitleTrack(ctx, librarydb.InsertSubtitleTrackParams{
				MediaObjectID: mediaObjectID, Ordinal: int64(ordinal), Source: source, FileName: track.FileName, Language: track.Language,
				Forced: boolToInt(track.Forced), HearingImpaired: boolToInt(track.HearingImpaired), Format: track.Format, SyncOffsetMs: syncOffset, Provider: provider, Score: score,
			}); err != nil {
				return fmt.Errorf("library: record subtitle track: %w", err)
			}
		}
		return nil
	})
}

// MissingMetricPrefix starts the counters holding how many videos of a library still lack a wanted subtitle, one per language
// ("subtitles_missing.en", and ".forced" after it for forced ones).
const MissingMetricPrefix = "subtitles_missing."

// RecordMissing replaces a library's per-language missing counters with figures, keyed "en" or "en.forced".
func (s Subtitles) RecordMissing(ctx context.Context, categoryID, at int64, figures map[string]int64) error {
	scope := fmt.Sprintf("category:%d", categoryID)
	return s.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		if err := queries.DeleteSubtitleMissingCounters(ctx, scope); err != nil {
			return fmt.Errorf("library: forget missing-subtitle counters: %w", err)
		}
		for key, count := range figures {
			if err := queries.SetCounter(ctx, librarydb.SetCounterParams{Scope: scope, Metric: MissingMetricPrefix + key, Value: count, UpdatedAt: at}); err != nil {
				return fmt.Errorf("library: record missing-subtitle counter: %w", err)
			}
		}
		return nil
	})
}

// ForWork lists the files of a work with their subtitles, files in id order; a file with none has an empty list.
func (s Subtitles) ForWork(ctx context.Context, workID int64) ([]SubtitleFile, error) {
	queries := librarydb.New(s.store.Read())
	paths, err := queries.ListWorkFilePaths(ctx, workID)
	if err != nil {
		return nil, fmt.Errorf("library: work file paths: %w", err)
	}
	rows, err := queries.ListWorkSubtitleTracks(ctx, workID)
	if err != nil {
		return nil, fmt.Errorf("library: work subtitle tracks: %w", err)
	}
	var files []SubtitleFile
	index := map[int64]int{}
	for _, path := range paths {
		if _, seen := index[path.MediaObjectID]; seen {
			continue
		}
		index[path.MediaObjectID] = len(files)
		files = append(files, SubtitleFile{MediaObjectID: path.MediaObjectID, RootFolderID: path.RootFolderID, RelPath: path.RelPath})
	}
	for _, row := range rows {
		at, known := index[row.MediaObjectID]
		if !known {
			continue
		}
		files[at].Tracks = append(files[at].Tracks, SubtitleTrack{
			Sidecar: row.Source == "sidecar", FileName: row.FileName, Language: row.Language,
			Forced: row.Forced != 0, HearingImpaired: row.HearingImpaired != 0, Format: row.Format, SyncOffsetMs: nullOffset(row.SyncOffsetMs), Provider: row.Provider, Score: int(row.Score),
		})
	}
	return files, nil
}

// Block records that a subtitle is not wanted for a file; blocking one twice changes nothing.
func (s Subtitles) Block(ctx context.Context, mediaObjectID int64, provider, subtitleID string, at int64) error {
	return s.store.Write(ctx, store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).BlockSubtitle(ctx, librarydb.BlockSubtitleParams{
			MediaObjectID: mediaObjectID, Provider: provider, SubtitleID: subtitleID, BlockedAt: at,
		})
	})
}

// Blocked lists the subtitles rejected for a file as "provider/id" keys.
func (s Subtitles) Blocked(ctx context.Context, mediaObjectID int64) (map[string]bool, error) {
	rows, err := librarydb.New(s.store.Read()).ListBlockedSubtitles(ctx, mediaObjectID)
	if err != nil {
		return nil, fmt.Errorf("library: blocked subtitles: %w", err)
	}
	blocked := make(map[string]bool, len(rows))
	for _, row := range rows {
		blocked[row.Provider+"/"+row.SubtitleID] = true
	}
	return blocked, nil
}

// VideoFile is a probed video with the work it belongs to, as the missing-subtitles walk reads it.
type VideoFile struct {
	MediaObjectID int64
	WorkID        int64
	Title         string
	// Year is the work's year, 0 when unknown.
	Year int
	// IMDb and TMDb are the work's ids at those providers, 0 when it has none.
	IMDb, TMDb   int64
	RootFolderID int64
	RelPath      string
	Tracks       []SubtitleTrack
}

// VideoFiles pages through the probed videos under roots, by media object id after afterID, each with its subtitle tracks.
func (s Subtitles) VideoFiles(ctx context.Context, rootFolderIDs []int64, afterID int64, pageSize int) ([]VideoFile, error) {
	if len(rootFolderIDs) == 0 {
		return nil, nil
	}
	roots, err := json.Marshal(rootFolderIDs)
	if err != nil {
		return nil, fmt.Errorf("library: subtitle roots: %w", err)
	}
	queries := librarydb.New(s.store.Read())
	rows, err := queries.ListVideoFilesInRoots(ctx, librarydb.ListVideoFilesInRootsParams{
		MinVersion: ProbeVersionCurrent, AfterID: afterID, RootIds: string(roots), PageSize: int64(pageSize),
	})
	if err != nil {
		return nil, fmt.Errorf("library: videos for subtitles: %w", err)
	}
	files := make([]VideoFile, len(rows))
	ids := make([]int64, len(rows))
	index := make(map[int64]int, len(rows))
	for at, row := range rows {
		files[at] = VideoFile{MediaObjectID: row.MediaObjectID, WorkID: row.WorkID, Title: row.CanonicalTitle, Year: int(row.Year), IMDb: numericID(row.ImdbID), TMDb: numericID(row.TmdbID), RootFolderID: row.RootFolderID, RelPath: row.RelPath}
		ids[at], index[row.MediaObjectID] = row.MediaObjectID, at
	}
	if len(ids) == 0 {
		return files, nil
	}
	encoded, err := json.Marshal(ids)
	if err != nil {
		return nil, fmt.Errorf("library: subtitle objects: %w", err)
	}
	tracks, err := queries.ListSubtitleTracksOf(ctx, string(encoded))
	if err != nil {
		return nil, fmt.Errorf("library: subtitle tracks: %w", err)
	}
	for _, row := range tracks {
		files[index[row.MediaObjectID]].Tracks = append(files[index[row.MediaObjectID]].Tracks, SubtitleTrack{
			Sidecar: row.Source == "sidecar", FileName: row.FileName, Language: row.Language,
			Forced: row.Forced != 0, HearingImpaired: row.HearingImpaired != 0, Format: row.Format, SyncOffsetMs: nullOffset(row.SyncOffsetMs), Provider: row.Provider, Score: int(row.Score),
		})
	}
	return files, nil
}

// VideoFile answers one video with its work and subtitle tracks; sql.ErrNoRows when it is no video or has no live path.
func (s Subtitles) VideoFile(ctx context.Context, mediaObjectID int64) (VideoFile, error) {
	queries := librarydb.New(s.store.Read())
	row, err := queries.GetVideoFileOf(ctx, mediaObjectID)
	if err != nil {
		return VideoFile{}, err
	}
	file := VideoFile{MediaObjectID: row.MediaObjectID, WorkID: row.WorkID, Title: row.CanonicalTitle, Year: int(row.Year), IMDb: numericID(row.ImdbID), TMDb: numericID(row.TmdbID), RootFolderID: row.RootFolderID, RelPath: row.RelPath}
	encoded, err := json.Marshal([]int64{mediaObjectID})
	if err != nil {
		return VideoFile{}, fmt.Errorf("library: subtitle objects: %w", err)
	}
	tracks, err := queries.ListSubtitleTracksOf(ctx, string(encoded))
	if err != nil {
		return VideoFile{}, fmt.Errorf("library: subtitle tracks: %w", err)
	}
	for _, track := range tracks {
		file.Tracks = append(file.Tracks, SubtitleTrack{
			Sidecar: track.Source == "sidecar", FileName: track.FileName, Language: track.Language,
			Forced: track.Forced != 0, HearingImpaired: track.HearingImpaired != 0, Format: track.Format, SyncOffsetMs: nullOffset(track.SyncOffsetMs), Provider: track.Provider, Score: int(track.Score),
		})
	}
	return file, nil
}

// numericID reads the digits of a provider id ("tt0123456", "603"); 0 when there are none.
func numericID(text string) int64 {
	digits := strings.TrimLeft(strings.TrimPrefix(text, "tt"), "0")
	id, err := strconv.ParseInt(digits, 10, 64)
	if err != nil {
		return 0
	}
	return id
}

func nullOffset(value sql.NullInt64) *int64 {
	if !value.Valid {
		return nil
	}
	return &value.Int64
}
