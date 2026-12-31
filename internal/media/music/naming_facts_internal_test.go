package music

import (
	"context"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/platform/mediatool"
)

func TestTrackNaming_SpellsWhatWasMeasured(t *testing.T) {
	tokens := []string{TokenAudioChannels, TokenAudioBitsPerSample, TokenAudioSampleRate, TokenQualityTitle, TokenAlbumDisambiguation, TokenArtistMbID}
	for _, tc := range []struct {
		facts TrackNaming
		want  []string
	}{
		{TrackNaming{}, []string{"", "", "", "", "", ""}},
		{TrackNaming{AudioCodec: "flac", AudioLossless: true, AudioBitDepth: 24, AudioSampleRate: 96000, AudioChannels: "stereo", AlbumDisambiguation: "live", ArtistMbID: "a-1"},
			[]string{"2.0", "24bit", "96kHz", "FLAC 24bit", "live", "a-1"}},
		{TrackNaming{AudioCodec: "flac", AudioLossless: true, AudioBitDepth: 16, AudioSampleRate: 44100, AudioChannels: "5.1(side)"},
			[]string{"5.1", "16bit", "44.1kHz", "FLAC", "", ""}},
		{TrackNaming{AudioCodec: "mp3", AudioBitRateKbps: 312, AudioChannels: "1"}, []string{"1.0", "", "", "MP3-320", "", ""}},
		{TrackNaming{AudioCodec: "aac", AudioBitRateKbps: 240}, []string{"", "", "", "AAC-240", "", ""}},
		{TrackNaming{AudioCodec: "pcm_s16le", AudioLossless: true, AudioChannels: "mono"}, []string{"1.0", "", "", "WAV", "", ""}},
		{TrackNaming{AudioCodec: "opus"}, []string{"", "", "", "OPUS", "", ""}},
	} {
		context := tc.facts.Context()
		got := make([]string, len(tokens))
		for index, token := range tokens {
			got[index] = context[token]
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%+v spells %q, want %q", tc.facts, got, tc.want)
		}
	}
}

func TestArriving_TakesTheTrackArtistAndMeasuresOnlyWhenTheNameAsks(t *testing.T) {
	probed := 0
	committer := Committer{probe: func(context.Context, string) (mediatool.Measured, bool) {
		probed++
		return mediatool.Measured{AudioCodec: "flac", BitDepth: 24, SampleRate: 48000, Channels: 2, OverallBitrate: 1_500_000}, true
	}}
	tags := mediatool.Tags{"artist": "Vessa Lund", "musicbrainz_albumartistid": "tagged"}
	names := func(format string) Naming { return Naming{Formats: map[string]string{SlotStandardTrack: format}} }

	got := committer.arriving(t.Context(), names("{Track ArtistName}"), "/in/a.flac", tags, unitNaming{})
	if want := (TrackNaming{TrackArtistName: "Vessa Lund", ArtistMbID: "tagged"}); probed != 0 || got != want {
		t.Errorf("probed %d times, facts = %+v, want none and %+v", probed, got, want)
	}

	got = committer.arriving(t.Context(), names("{Quality Title}"), "/in/a.flac", tags,
		unitNaming{disambiguation: "band", artistMbID: "known", albumDisambiguation: "live"})
	want := TrackNaming{
		TrackArtistName: "Vessa Lund", ArtistDisambiguation: "band", ArtistMbID: "known", AlbumDisambiguation: "live",
		AudioCodec: "flac", AudioBitRateKbps: 1500, AudioChannels: "2", AudioBitDepth: 24, AudioSampleRate: 48000, AudioLossless: true,
	}
	if probed != 1 || got != want {
		t.Errorf("probed %d times, facts = %+v, want one and %+v", probed, got, want)
	}
}
