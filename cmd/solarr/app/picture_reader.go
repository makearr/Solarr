package app

import (
	"context"

	"github.com/makearr/Solarr/internal/db/library"
)

// pictureReader lists what a media type's picture sweep keeps: its library's pictures and the pictures of the Discover
// suggestions of its libraries.
type pictureReader struct {
	library.SeriesReader
	suggestions library.Recommendations
	libraries   func() []int64
}

func (p *process) pictureReader(mediaType string) pictureReader {
	return pictureReader{
		SeriesReader: library.NewSeriesReader(p.library), suggestions: library.NewRecommendations(p.library),
		libraries: p.libraryIDsOf(mediaType),
	}
}

// SuggestionPicturesOf implements picturesweep.SuggestionReader.
func (r pictureReader) SuggestionPicturesOf(ctx context.Context, _ string, limit int) ([]string, error) {
	ids := r.libraries()
	if len(ids) == 0 {
		return nil, nil
	}
	return r.suggestions.PostersOf(ctx, ids, int64(limit))
}
