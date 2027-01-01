package storage

import (
	"cmp"
	"context"
	"database/sql"
	"errors"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/subtitlefile"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/metadata/subtitleprovider"
	"github.com/makearr/Solarr/internal/service/subtitles"
)

// Subtitles satisfies apiserver.SubtitleService over the library's subtitle record and the subtitle service.
type Subtitles struct {
	Store    library.Subtitles
	Lister   subtitles.Lister
	Registry *media.Registry
	Fetcher  *subtitles.Fetcher
	// CategoryOfRoot answers the library a root folder belongs to, 0 for none.
	CategoryOfRoot func(rootFolderID int64) int64
}

var _ apiserver.SubtitleService = Subtitles{}

// WorkSubtitles implements apiserver.SubtitleService.
func (s Subtitles) WorkSubtitles(ctx context.Context, workID int64) ([]apiserver.SubtitleFileRow, error) {
	files, err := s.Store.ForWork(ctx, workID)
	if err != nil {
		return nil, err
	}
	rows := make([]apiserver.SubtitleFileRow, len(files))
	for index, file := range files {
		rows[index] = apiserver.SubtitleFileRow{MediaObjectID: file.MediaObjectID, RootFolderID: file.RootFolderID, RelPath: file.RelPath}
		for _, track := range file.Tracks {
			rows[index].Tracks = append(rows[index].Tracks, apiserver.SubtitleTrackRow{
				Sidecar: track.Sidecar, FileName: track.FileName, Language: track.Language, Forced: track.Forced, HearingImpaired: track.HearingImpaired, Format: track.Format, SyncOffsetMs: track.SyncOffsetMs,
			})
		}
	}
	return rows, nil
}

// Missing implements apiserver.SubtitleService.
func (s Subtitles) Missing(ctx context.Context, categoryID, afterID int64, limit int) ([]apiserver.MissingSubtitleRow, int64, error) {
	return missingRows(s.Lister.Missing(ctx, categoryID, afterID, limit))
}

// MissingIn implements apiserver.SubtitleService.
func (s Subtitles) MissingIn(ctx context.Context, categoryID, afterID int64, language string, limit int) ([]apiserver.MissingSubtitleRow, int64, error) {
	return missingRows(s.Lister.MissingIn(ctx, categoryID, afterID, language, limit))
}

func missingRows(found []subtitles.WantedFile, next int64, err error) ([]apiserver.MissingSubtitleRow, int64, error) {
	if err != nil {
		return nil, 0, err
	}
	rows := make([]apiserver.MissingSubtitleRow, len(found))
	for index, one := range found {
		rows[index] = apiserver.MissingSubtitleRow{
			MediaObjectID: one.File.MediaObjectID, WorkID: one.File.WorkID, RootFolderID: one.File.RootFolderID, Title: one.File.Title, RelPath: one.File.RelPath,
		}
		for _, want := range one.Missing {
			rows[index].Missing = append(rows[index].Missing, apiserver.MissingSubtitleWant{Language: want.Language, Forced: want.Forced})
		}
	}
	return rows, next, nil
}

// VideoLibrary implements apiserver.SubtitleService.
func (s Subtitles) VideoLibrary(mediaType string) bool {
	module, found := s.Registry.Module(media.Key(mediaType))
	return found && module.Descriptor().VideoFiles
}

// videoOfWork reads the video file and checks it belongs to the work.
func (s Subtitles) videoOfWork(ctx context.Context, workID, mediaObjectID int64) (library.VideoFile, error) {
	file, err := s.Store.VideoFile(ctx, mediaObjectID)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && file.WorkID != workID) {
		return library.VideoFile{}, apiserver.ErrNoSuchSubtitleFile
	}
	return file, err
}

// SearchSubtitles implements apiserver.SubtitleService.
func (s Subtitles) SearchSubtitles(ctx context.Context, workID, mediaObjectID int64, language string, forced bool, hearingImpaired string) ([]apiserver.SubtitleCandidateRow, []string, string, error) {
	file, err := s.videoOfWork(ctx, workID, mediaObjectID)
	if err != nil {
		return nil, nil, "", err
	}
	policy, err := s.Lister.PolicyOf(ctx, workID, s.CategoryOfRoot(file.RootFolderID))
	if err != nil {
		return nil, nil, "", err
	}
	if hearingImpaired != "" {
		policy.HearingImpaired = subtitlefile.HearingRule(hearingImpaired)
	}
	rule := string(cmp.Or(policy.HearingImpaired, subtitlefile.Fallback))
	found, failed, err := s.Fetcher.Search(ctx, file, language, forced, policy)
	if err != nil {
		return nil, nil, "", err
	}
	rows := make([]apiserver.SubtitleCandidateRow, len(found))
	for index, one := range found {
		rows[index] = apiserver.SubtitleCandidateRow{
			Provider: one.Provider, ID: one.ID, Language: one.Language, Release: one.Release, Forced: one.Forced, HearingImpaired: one.HearingImpaired,
			HashMatch: one.HashMatch, Downloads: one.Downloads, Score: one.Decision.Score, Rejected: string(one.Decision.Rejected),
		}
		for _, component := range one.Decision.Components {
			rows[index].Components = append(rows[index].Components, apiserver.SubtitleComponentRow{Name: component.Name, Points: component.Points})
		}
	}
	return rows, failed, rule, nil
}

// DownloadSubtitle implements apiserver.SubtitleService.
func (s Subtitles) DownloadSubtitle(ctx context.Context, workID int64, choice apiserver.SubtitleChoiceRow) (apiserver.SubtitleTrackRow, error) {
	file, err := s.videoOfWork(ctx, workID, choice.MediaObjectID)
	if err != nil {
		return apiserver.SubtitleTrackRow{}, err
	}
	candidate := subtitles.Candidate{Candidate: subtitleprovider.Candidate{
		Provider: choice.Provider, ID: choice.ID, Language: choice.Language, Forced: choice.Forced, HearingImpaired: choice.HearingImpaired,
	}, Manual: true}
	track, err := s.Fetcher.Fetch(ctx, file, candidate, file.Tracks)
	switch {
	case errors.Is(err, subtitles.ErrExists):
		return apiserver.SubtitleTrackRow{}, apiserver.ErrSubtitleTaken
	case errors.Is(err, subtitles.ErrReadOnly):
		return apiserver.SubtitleTrackRow{}, apiserver.ErrSubtitleReadOnly
	case errors.Is(err, subtitles.ErrDownload):
		return apiserver.SubtitleTrackRow{}, errors.Join(apiserver.ErrSubtitleProviderFailed, err)
	case err != nil:
		return apiserver.SubtitleTrackRow{}, err
	}
	return apiserver.SubtitleTrackRow{
		Sidecar: true, FileName: track.FileName, Language: track.Language, Forced: track.Forced, HearingImpaired: track.HearingImpaired, Format: track.Format, SyncOffsetMs: track.SyncOffsetMs,
	}, nil
}

// BlockSubtitle implements apiserver.SubtitleService.
func (s Subtitles) BlockSubtitle(ctx context.Context, workID int64, choice apiserver.SubtitleChoiceRow) error {
	if _, err := s.videoOfWork(ctx, workID, choice.MediaObjectID); err != nil {
		return err
	}
	return s.Fetcher.Reject(ctx, choice.MediaObjectID, choice.Provider, choice.ID)
}
