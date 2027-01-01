package music

import (
	"path"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/platform/filekind"
)

var (
	_ batch.Fitter      = Importer{}
	_ batch.VideoHolder = Importer{}
)

// HoldsVideo implements batch.VideoHolder: only a library that switched music videos on, as the video kinds have.
func (i Importer) HoldsVideo(categoryID int64) bool {
	if i.config.Categories == nil {
		return false
	}
	category, found := i.config.Categories.Category(categoryID)
	return found && category.MusicVideos
}

// Fit implements batch.Fitter: a folder of sound alone is an album, unless an audiobook's own file is among it;
// a folder of video alone could be a concert film, but a movie library's own guess outranks it and a stub-sized clip is none.
func (Importer) Fit(unit inspect.Unit) float64 {
	if isVideoUnit(unit) {
		// A clip too small for a film or an episode is a stub or a short scene, not a concert film another type passed over.
		if !slices.ContainsFunc(unit.Media, func(file inspect.File) bool { return file.SizeBytes >= inspect.VideoSizeFloorBytes }) {
			return 0
		}
		return batch.FitFallback
	}
	fit := batch.FitLikely
	for _, file := range unit.Media {
		switch {
		case filekind.Of(file.RelPath) != filekind.Audio:
			return 0
		case strings.EqualFold(path.Ext(file.RelPath), ".m4b"):
			fit = batch.FitPossible
		}
	}
	return fit
}
