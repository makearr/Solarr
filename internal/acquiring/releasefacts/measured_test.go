package releasefacts_test

import (
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/acquiring/releasefacts"
	"github.com/makearr/Solarr/internal/identify/parsetv"
	"github.com/makearr/Solarr/internal/identify/score"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

func TestFromMeasuredStandsTheProbeInForTheFileFacts(t *testing.T) {
	got := releasefacts.FromMeasured(mediatool.Measured{
		Width: 1920, Height: 1080, VideoCodec: "hevc", AudioCodec: "aac", ChannelLayout: "5.1", HDR: "hdr10",
		FormatName: "matroska", VideoBitrate: 4_000_000, Duration: 45 * time.Minute,
	}, "dir/Example.Show.S01E01.1080p.WEB-DL.mkv")
	want := score.FileFacts{
		Source: "webdl", Resolution: "1080p", VideoCodec: "hevc", HDR: "hdr10", AudioCodec: "aac", AudioChannels: "5.1",
		VideoBitrate: 4_000_000, DurationMs: 2_700_000, Width: 1920, Height: 1080, Container: "matroska",
	}
	if got.File.Source != want.Source || got.File.Resolution != want.Resolution || got.File.VideoCodec != want.VideoCodec || got.File.AudioChannels != want.AudioChannels ||
		got.File.DurationMs != want.DurationMs || got.File.Container != want.Container || got.File.HDR != want.HDR {
		t.Errorf("facts = %+v, want %+v", got.File, want)
	}
}

// A name's claims win and the probe fills the rest; English as the only audio language is left out, as in Sonarr and Radarr.
func TestVideoNameOf(t *testing.T) {
	measured := releasefacts.NameFactsOf(mediatool.Measured{
		Width: 1920, Height: 1080, VideoCodec: "hevc", AudioCodec: "aac", Channels: 2, AudioLanguages: []string{"en", "de", "en"}, SubtitleLanguages: []string{"en"},
	})
	got := releasefacts.VideoNameOf(parsetv.Claims{VideoCodec: "x265"}, measured)
	want := releasefacts.VideoName{
		QualityTitle: "1080p", VideoCodec: "X265", AudioCodec: "AAC", AudioChannels: "2", AudioLanguages: "[EN+DE]", SubtitleLanguages: "[EN]",
	}
	if got != want {
		t.Errorf("name = %+v\nwant %+v", got, want)
	}
	measured.AudioLanguages, measured.VideoCodec = []string{"en"}, "h265"
	if got := releasefacts.VideoNameOf(parsetv.Claims{}, measured); got.AudioLanguages != "" || got.VideoCodec != "H265" {
		t.Errorf("English only = %+v", got)
	}
}
