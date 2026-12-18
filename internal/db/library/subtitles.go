package library

import (
	"context"
	"database/sql"
	"fmt"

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
		if err := queries.DeleteSubtitleTracks(ctx, mediaObjectID); err != nil {
			return fmt.Errorf("library: forget subtitle tracks: %w", err)
		}
		for ordinal, track := range tracks {
			source := "embedded"
			if track.Sidecar {
				source = "sidecar"
			}
			if err := queries.InsertSubtitleTrack(ctx, librarydb.InsertSubtitleTrackParams{
				MediaObjectID: mediaObjectID, Ordinal: int64(ordinal), Source: source, FileName: track.FileName, Language: track.Language,
				Forced: boolToInt(track.Forced), HearingImpaired: boolToInt(track.HearingImpaired), Format: track.Format,
			}); err != nil {
				return fmt.Errorf("library: record subtitle track: %w", err)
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
			Forced: row.Forced != 0, HearingImpaired: row.HearingImpaired != 0, Format: row.Format,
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
