package releasefacts_test

import (
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/acquiring/releasefacts"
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
