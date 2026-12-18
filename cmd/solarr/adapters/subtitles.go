package adapters

import (
	"context"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
)

// Subtitles satisfies apiserver.SubtitleReader over the library's subtitle record.
type Subtitles struct{ Store library.Subtitles }

var _ apiserver.SubtitleReader = Subtitles{}

// WorkSubtitles implements apiserver.SubtitleReader.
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
