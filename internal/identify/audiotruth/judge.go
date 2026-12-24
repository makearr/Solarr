package audiotruth

import "github.com/makearr/Solarr/internal/identify/model"

// The thresholds are SoulSync's (ATTRIBUTION.md): what a lossy encoder of about 128 kbps leaves behind is a wall.
const (
	midFloorDB   = -72.0
	topCeilingDB = -85.0
	cliffDB      = 32.0
	// SliceSeconds is how long each measured slice is.
	SliceSeconds = 30.0
	// MinLengthSeconds and MinSampleRate are what the band test needs to say anything.
	MinLengthSeconds = 8.0
	MinSampleRate    = 44100

	minDecodedRatio = 0.85
	maxSilenceRatio = 0.5
)

// sliceShares are where the slices start, as shares of the length: an intro and an outro are often quiet.
var sliceShares = []float64{0.2, 0.5, 0.8}

// SliceStarts are the seconds each slice begins at; a short file has fewer than three.
func SliceStarts(length float64) []float64 {
	var starts []float64
	for _, share := range sliceShares {
		start := max(0, min(length*share, length-SliceSeconds))
		start = float64(int64(start*10+0.5)) / 10
		if len(starts) == 0 || starts[len(starts)-1] != start {
			starts = append(starts, start)
		}
	}
	return starts
}

// Readable says a slice has enough in the middle band to be judged at all.
func Readable(midDB float64) bool { return midDB >= midFloorDB }

// SliceSuspect says one readable slice shows the cut.
func SliceSuspect(midDB, topDB float64) bool {
	return Readable(midDB) && topDB <= topCeilingDB && midDB-topDB >= cliffDB
}

// JudgeSlices is suspect only when every readable slice shows the cut and at least two were readable (one when the file
// has only one slice). A single readable slice with real top end clears the file.
func JudgeSlices(slices []model.BandLevel) Origin {
	readable := 0
	for _, one := range slices {
		if one.MidDB == nil || one.TopDB == nil || !Readable(*one.MidDB) {
			continue
		}
		if !SliceSuspect(*one.MidDB, *one.TopDB) {
			return OriginNone
		}
		readable++
	}
	needed := 2
	if len(slices) == 1 {
		needed = 1
	}
	if readable < needed {
		return OriginUnknown
	}
	return OriginSuspect
}

// Truncated says far less audio decodes than the file states.
func (f Facts) Truncated() bool {
	return f.Decoded && !f.DSD && f.ContainerMs > 0 && float64(f.DecodedMs) < float64(f.ContainerMs)*minDecodedRatio
}

// SilencePadded says more than half the file is silent.
func (f Facts) SilencePadded() bool {
	return f.Decoded && f.ContainerMs > 0 && float64(f.SilenceMs) > float64(f.ContainerMs)*maxSilenceRatio
}

// Corrupt says a lossless file did not decode cleanly; lossy containers are full of harmless complaints.
func (f Facts) Corrupt() bool { return f.Decoded && f.Lossless && f.DecodeErrors > 0 }

// previewRatio and previewShortfallMs are how much shorter than the known length a file is to be a clip of the track
// and not another cut of it.
const (
	previewRatio       = 0.5
	previewShortfallMs = 60_000
)

// ShorterThanKnown says a file holds less than half the length the providers know for its track, by over a minute.
func (f Facts) ShorterThanKnown(knownMs int64) bool {
	return f.Decoded && !f.DSD && knownMs > 0 && float64(f.DecodedMs) < float64(knownMs)*previewRatio &&
		knownMs-f.DecodedMs > previewShortfallMs
}
