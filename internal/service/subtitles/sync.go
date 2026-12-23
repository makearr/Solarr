package subtitles

import (
	"context"
	"encoding/binary"
	"strconv"

	"github.com/makearr/Solarr/internal/identify/subtitlesync"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

const (
	// syncWindowStart skips the opening credits; syncWindowLength is the stretch of audio the cues are laid over.
	syncWindowStartSec  = 120
	syncWindowLengthSec = 900
	// syncMaxShiftMs is the farthest a subtitle is moved: a subtitle further off is another cut, not a late one.
	syncMaxShiftMs = 60000
	// syncMinConfidence is the share of cue time that must meet speech at the shift before it is applied.
	syncMinConfidence = 0.5
)

// Syncer measures a subtitle against the audio of its video.
type Syncer interface {
	// Measure answers the shift a subtitle needs; ok is false when the audio or the cues are not enough to tell.
	Measure(ctx context.Context, videoPath string, subtitle []byte) (subtitlesync.Result, bool)
}

// AudioSyncer decodes a stretch of the video's audio with ffmpeg and compares the cues to its speech.
type AudioSyncer struct{ Runner mediatool.Runner }

// Measure implements Syncer.
func (a AudioSyncer) Measure(ctx context.Context, videoPath string, subtitle []byte) (subtitlesync.Result, bool) {
	cues := subtitlesync.Cues(subtitle)
	if len(cues) == 0 {
		return subtitlesync.Result{}, false
	}
	// A short video has nothing at two minutes in, so it is read from its start.
	for _, start := range []int{syncWindowStartSec, 0} {
		pcm, err := a.Runner.Run(ctx, "ffmpeg", "-v", "error", "-ss", strconv.Itoa(start), "-t", strconv.Itoa(syncWindowLengthSec),
			"-protocol_whitelist", "file", "-i", videoPath, "-vn", "-sn", "-ac", "1", "-ar", strconv.Itoa(subtitlesync.SampleRate), "-f", "s16le", "-")
		if err != nil || len(pcm) < 2*subtitlesync.SampleRate*60 {
			continue
		}
		samples := make([]int16, len(pcm)/2)
		for index := range samples {
			samples[index] = int16(binary.LittleEndian.Uint16(pcm[2*index:]))
		}
		return subtitlesync.Measure(cues, subtitlesync.Speech(samples), int64(start)*1000, syncMaxShiftMs)
	}
	return subtitlesync.Result{}, false
}
