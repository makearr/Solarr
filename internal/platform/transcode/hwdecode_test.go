package transcode_test

import (
	"testing"

	"github.com/makearr/Solarr/internal/platform/transcode"
)

func TestHardwareDecodable_TakesWhatTheDecodersTakeAndSendsTheRestToTheCPU(t *testing.T) {
	for _, c := range []struct {
		codec string
		depth int
		want  bool
	}{
		{"h264", 8, true}, {"h264", 0, true}, {"h264", 10, false}, {"hevc", 10, true}, {"hevc", 12, false}, {"vp9", 10, true}, {"av1", 8, true},
		{"mpeg2video", 8, true}, {"mpeg4", 8, false}, {"prores", 10, false}, {"", 8, false},
	} {
		if got := transcode.HardwareDecodable(c.codec, c.depth); got != c.want {
			t.Errorf("%s %d-bit: %v, want %v", c.codec, c.depth, got, c.want)
		}
	}
	for engine, want := range map[transcode.Accel]bool{transcode.QSV: true, transcode.VAAPI: true, transcode.NVENC: true, transcode.Software: false} {
		if transcode.CanKeepFramesOnGPU(engine) != want {
			t.Errorf("CanKeepFramesOnGPU(%s) = %v, want %v", engine, !want, want)
		}
	}
}
