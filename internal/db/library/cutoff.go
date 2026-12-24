package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"path"
	"strings"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/identify/model"
)

// CutoffItem is one monitored album with all its tracks, as M1d's cutoff check reads it.
type CutoffItem struct {
	ID, WorkID, CategoryID, ProfileID int64
	State                             string
	PresentCount                      int64
}

// CutoffPage pages through monitored COMPLETE and UPGRADABLE albums by id.
func (d Desired) CutoffPage(ctx context.Context, afterID, limit int64) ([]CutoffItem, error) {
	rows, err := librarydb.New(d.store.Read()).ListAlbumItemsForCutoff(ctx, librarydb.ListAlbumItemsForCutoffParams{
		AfterID: afterID, PageSize: limit,
	})
	if err != nil {
		return nil, fmt.Errorf("library: cutoff page: %w", err)
	}
	items := make([]CutoffItem, len(rows))
	for index, row := range rows {
		items[index] = CutoffItem{
			ID: row.ID, WorkID: row.WorkID, CategoryID: row.CategoryID, ProfileID: row.ProfileID,
			State: row.State, PresentCount: row.PresentCount,
		}
	}
	return items, nil
}

// MeasuredFile is what probing measured of one of an album's files; Measured is false until it has.
type MeasuredFile struct {
	MediaObjectID int64
	// MediaRef is the track the file covers.
	MediaRef    string
	Measured    bool
	AudioCodec  string
	Extension   string
	BitrateKbps int64
	Lossless    bool
	// AudioLanguages and LyricsLanguages are what the probe read from the tags; empty when none was stated.
	AudioLanguages, LyricsLanguages []string
	// ReleaseTitle, ReleaseSource, ReleaseGroup and Revision are what was known of the release the file came in; Revision
	// is 0 when nothing was, 2 and up for a proper or repack.
	ReleaseTitle, ReleaseSource, ReleaseGroup string
	Revision                                  int64
	// LossyOrigin holds the measured slices of a lossless file found to be made from a lossy one; empty otherwise.
	LossyOrigin []model.BandLevel
}

// MeasuredFiles answers what the probe measured of each file of a work's album.
func (d Desired) MeasuredFiles(ctx context.Context, workID int64) ([]MeasuredFile, error) {
	rows, err := librarydb.New(d.store.Read()).ListPartFilesForWork(ctx, workID)
	if err != nil {
		return nil, fmt.Errorf("library: measured files of work %d: %w", workID, err)
	}
	files := make([]MeasuredFile, len(rows))
	for index, row := range rows {
		files[index] = MeasuredFile{
			MediaObjectID: row.MediaObjectID, MediaRef: row.MediaRef, Measured: row.AudioCodec.Valid, AudioCodec: row.AudioCodec.String,
			Extension:      strings.ToLower(strings.TrimPrefix(path.Ext(row.RelPath), ".")),
			BitrateKbps:    bitrateKbps(row.OverallBitrate, row.AudioBitrate, false),
			Lossless:       row.Lossless.Valid && row.Lossless.Int64 == 1,
			AudioLanguages: jsonStrings(row.Languages), LyricsLanguages: jsonStrings(row.LyricsLanguages),
			ReleaseTitle: row.ReleaseTitle.String, ReleaseSource: row.ReleaseSource.String, ReleaseGroup: row.RecordedGroup.String, Revision: row.Revision.Int64,
		}
		if row.LossySlices != "" {
			if err := json.Unmarshal([]byte(row.LossySlices), &files[index].LossyOrigin); err != nil {
				return nil, fmt.Errorf("library: measured files of work %d: %w", workID, err)
			}
		}
	}
	return files, nil
}

// SetAlbumState records an album item's COMPLETE or UPGRADABLE, keeping its present count.
func (d Desired) SetAlbumState(ctx context.Context, itemID int64, state string, presentCount int64) error {
	err := d.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).SetDesiredItemState(ctx, librarydb.SetDesiredItemStateParams{
			State: state, PresentCount: presentCount, ID: itemID,
		})
	})
	if err != nil {
		return fmt.Errorf("library: set item %d state: %w", itemID, err)
	}
	return nil
}

// DownloadedFiles answers which of a work's files a Solarr download brought in.
func (d Desired) DownloadedFiles(ctx context.Context, workID int64) (map[int64]bool, error) {
	ids, err := librarydb.New(d.store.Read()).ListDownloadedFilesForWork(ctx, workID)
	if err != nil {
		return nil, fmt.Errorf("library: downloaded files of work %d: %w", workID, err)
	}
	downloaded := make(map[int64]bool, len(ids))
	for _, id := range ids {
		downloaded[id] = true
	}
	return downloaded, nil
}
