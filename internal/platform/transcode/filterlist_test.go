package transcode

import (
	"context"
	"errors"
	"os"
	"testing"
)

// The real `ffmpeg -hide_banner -filters` of the image's ffmpeg 8: every filter the setup form offers is listed, flag
// columns of two letters included.
func TestListedFilters_ReadsTheRealFFmpegListing(t *testing.T) {
	raw, err := os.ReadFile("testdata/ffmpeg8-filters.txt")
	if err != nil {
		t.Fatal(err)
	}
	listed := listedFilters(raw)
	for _, name := range FilterNeeds() {
		if !listed[name] {
			t.Errorf("%s is in the listing but was not read", name)
		}
	}
	for _, name := range []string{"hqdn3d", "loudnorm", "acompressor", "nlmeans", "deblock", "vibrance", "abench"} {
		if !listed[name] {
			t.Errorf("%s not read from the listing", name)
		}
	}
	for _, not := range []string{"=", "Filters:", "T..", "pp"} {
		if listed[not] {
			t.Errorf("%q was read as a filter", not)
		}
	}
}

type failingRunner struct{}

func (failingRunner) Run(context.Context, string, ...string) ([]byte, error) {
	return nil, errors.New("no ffmpeg")
}
func (failingRunner) Lookup(string) error { return nil }

func TestBuiltFilters_AnUnaskedFFmpegIsNotTheSameAsOneWithoutThem(t *testing.T) {
	if got := builtFilters(t.Context(), failingRunner{}); got != nil {
		t.Errorf("a failed ask gave %v, want nil: not checked", got)
	}
}
