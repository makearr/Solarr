package findings

import (
	"fmt"
	"strconv"

	"github.com/makearr/Solarr/internal/identify/audiotruth"
	"github.com/makearr/Solarr/internal/identify/model"
)

// AudioFile is what the audio checks read about one file.
type AudioFile struct {
	Facts audiotruth.Facts
	// KnownMs is the length the providers give the track, 0 when they give none.
	KnownMs int64
	// TagAudioChanged says the last tag write was thrown away because the audio differed afterwards.
	TagAudioChanged bool
}

// AudioVerdict is one check's answer for a file.
type AudioVerdict struct {
	Check    Key
	Failing  bool
	Evidence []Fact
}

// EvaluateAudio answers every audio check that can tell; a check whose fact is unknown is left out.
func EvaluateAudio(file AudioFile) []AudioVerdict {
	facts := file.Facts
	var out []AudioVerdict
	add := func(check Key, failing bool, evidence ...Fact) {
		if !failing {
			evidence = nil
		}
		out = append(out, AudioVerdict{Check: check, Failing: failing, Evidence: evidence})
	}
	if facts.Decoded {
		add(AudioCorrupt, facts.Corrupt(), Fact{"decode_errors", strconv.FormatInt(facts.DecodeErrors, 10)})
		add(AudioTruncated, facts.Truncated(), Fact{"decoded", clockText(facts.DecodedMs)}, Fact{"container", clockText(facts.ContainerMs)})
		if file.KnownMs > 0 {
			add(AudioShorterThanListed, facts.ShorterThanKnown(file.KnownMs),
				Fact{"decoded", clockText(facts.DecodedMs)}, Fact{"known", clockText(file.KnownMs)})
		}
		add(AudioSilencePadded, facts.SilencePadded(), Fact{"silence", clockText(facts.SilenceMs)}, Fact{"decoded", clockText(facts.DecodedMs)})
	}
	if facts.LossyOrigin != audiotruth.OriginUnknown {
		add(AudioFakeLossless, facts.LossyOrigin == audiotruth.OriginSuspect, sliceFacts(facts.Slices)...)
	}
	if facts.FlacMD5 == audiotruth.MD5OK || facts.FlacMD5 == audiotruth.MD5Mismatch {
		add(AudioFlacMD5, facts.FlacMD5 == audiotruth.MD5Mismatch)
	}
	add(TagWriteAudioChanged, file.TagAudioChanged)
	return out
}

func clockText(ms int64) string {
	seconds := (ms + 500) / 1000
	return fmt.Sprintf("%d:%02d", seconds/60, seconds%60)
}

func sliceFacts(slices []model.BandLevel) []Fact {
	var out []Fact
	for _, slice := range slices {
		if slice.MidDB == nil || slice.TopDB == nil {
			continue
		}
		out = append(out, Fact{"slice", fmt.Sprintf("%s: %.0f dB / %.0f dB", clockText(int64(slice.Offset*1000)), *slice.MidDB, *slice.TopDB)})
	}
	return out
}
