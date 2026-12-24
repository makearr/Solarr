package score

import (
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/identify/model"
)

// A FLAC made from a lossy file is judged as a 128 kbps MP3: a real MP3 320 beats it, and it meets no lossless target.
func TestAsLossy_AFakeFlacLosesToARealMP3320AndIsJudgedAsAn128(t *testing.T) {
	profile := musicStandardProfile(t)
	mid, top := -40.0, -95.0
	slices := []model.BandLevel{{Offset: 30, MidDB: &mid, TopDB: &top}}
	flac := FileFacts{AudioCodec: "flac", Container: "flac", Extension: "flac", Lossless: true, SampleRate: 44100, BitDepth: 16, OverallBitrate: 900_000}
	fake := Evaluate(profile, Facts{File: flac.AsLossy(slices)}, nil)
	as128 := Evaluate(profile, Facts{File: FileFacts{AudioCodec: "mp3", Container: "mp3", Extension: "mp3", SampleRate: 44100, AudioBitrate: 128_000, OverallBitrate: 128_000}}, nil)
	as128.Components = append(as128.Components, model.ScoreComponent{Rule: model.ScoreLossyOrigin, Label: "Made from a lossy file", Levels: slices})
	if !reflect.DeepEqual(fake, as128) {
		t.Errorf("fake = %+v\nwant  %+v", fake, as128)
	}
	real320 := Evaluate(profile, Facts{File: FileFacts{AudioCodec: "mp3", SampleRate: 44100, AudioBitrate: 320_000, OverallBitrate: 320_000}}, nil)
	if winner, _ := model.Compare(real320.Quality, fake.Quality); winner != -1 {
		t.Errorf("winner = %d, want the real MP3 320", winner)
	}
}
