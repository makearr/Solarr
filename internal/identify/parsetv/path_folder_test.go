package parsetv_test

import (
	"slices"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/identify/parsetv"
)

func TestParsePath_SeasonDirectoryNamesNoEpisode(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for path, want := range map[string][]int{
		"Harbour Lights (2025)/Season 02/qzkvmhbrtw.mkv":   nil,
		"Harbour Lights/Season 05/Lantern.mkv":             nil,
		"Harbour Lights/Season 01/Harbour Lights - 07.mkv": {7},
		"Harbour Lights/07.mkv":                            {7},
	} {
		info, _ := parsetv.ParsePath(path, now)
		if !slices.Equal(info.AbsoluteNumbers, want) {
			t.Errorf("%s: absolute %v, want %v", path, info.AbsoluteNumbers, want)
		}
	}
}

func TestParse_ANumberEndingTheTitleStartsNoRange(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for name, want := range map[string]struct {
		title   string
		numbers []int
	}{
		"Harbour 13 - 041.mkv":              {"Harbour 13", []int{41}},
		"Harbour - 01 - 04 [1080p]":         {"Harbour", []int{1, 2, 3, 4}},
		"[Grp] Harbour 21 - 101 [480p].mkv": {"Harbour 21", []int{101}},
	} {
		info, ok := parsetv.Parse(name, now)
		if !ok || info.SeriesTitle != want.title || !slices.Equal(info.AbsoluteNumbers, want.numbers) {
			t.Errorf("%s: %v %q %v, want %q %v", name, ok, info.SeriesTitle, info.AbsoluteNumbers, want.title, want.numbers)
		}
	}
}
