package tv

import (
	"slices"
	"testing"
	"time"
)

func TestSeasonDirectoryNamesNoEpisode(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for relPath, want := range map[string][]int{
		"Harbour Lights (2025)/Season 02/qzkvmhbrtw.mkv":   nil,
		"Harbour Lights/Season 05/Lantern.mkv":             nil,
		"Harbour Lights/Season 01/Harbour Lights - 07.mkv": {7},
		"Harbour Lights/07.mkv":                            {7},
	} {
		info, _ := parsePath(relPath, now)
		if !slices.Equal(info.AbsoluteNumbers, want) {
			t.Errorf("%s: absolute %v, want %v", relPath, info.AbsoluteNumbers, want)
		}
	}
}
