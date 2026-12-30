package review

import (
	"slices"
	"testing"
)

func TestNameClaims(t *testing.T) {
	for name, want := range map[string]struct {
		quality   string
		languages []string
	}{
		"Invented.Title.2031.1080p.BluRay.x264-GRP.mkv": {quality: "1080p bluray h264"},
		"notes": {},
	} {
		quality, languages := nameClaims(name)
		if quality != want.quality || !slices.Equal(languages, want.languages) {
			t.Errorf("nameClaims(%q) = %q %v, want %q %v", name, quality, languages, want.quality, want.languages)
		}
	}
}
