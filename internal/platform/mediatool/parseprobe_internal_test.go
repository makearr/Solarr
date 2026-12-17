package mediatool

import "testing"

func TestParseProbeReadsTheColourDepthOfThePictureAndCountsChapters(t *testing.T) {
	output := []byte(`{"format":{"format_name":"matroska","duration":"60"},
	  "streams":[{"codec_type":"video","codec_name":"hevc","width":1920,"height":1080,"pix_fmt":"yuv420p10le"},
	             {"codec_type":"audio","codec_name":"aac","bits_per_raw_sample":"16"}],
	  "chapters":[{"id":0},{"id":1},{"id":2}]}`)
	probe, err := parseProbe(output)
	if err != nil {
		t.Fatal(err)
	}
	if probe.Measured.VideoBitDepth != 10 || probe.Measured.BitDepth != 16 || probe.Measured.Chapters != 3 {
		t.Errorf("video depth %d, audio depth %d, chapters %d; want 10, 16, 3", probe.Measured.VideoBitDepth, probe.Measured.BitDepth, probe.Measured.Chapters)
	}
}
