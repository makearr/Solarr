package adapters

import (
	"context"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/service/subtitles"
)

// Subtitles satisfies apiserver.SubtitleService over the library's subtitle record and the subtitle service.
type Subtitles struct {
	Store    library.Subtitles
	Lister   subtitles.Lister
	Registry *media.Registry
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
				Sidecar: track.Sidecar, FileName: track.FileName, Language: track.Language, Forced: track.Forced, HearingImpaired: track.HearingImpaired, Format: track.Format,
			})
		}
	}
	return rows, nil
}

// Missing implements apiserver.SubtitleService.
func (s Subtitles) Missing(ctx context.Context, categoryID, afterID int64, limit int) ([]apiserver.MissingSubtitleRow, int64, error) {
	found, next, err := s.Lister.Missing(ctx, categoryID, afterID, limit)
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
