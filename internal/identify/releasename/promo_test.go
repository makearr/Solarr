package releasename_test

import (
	"testing"

	"github.com/makearr/Solarr/internal/identify/releasename"
)

func TestNamesPromo(t *testing.T) {
	for _, one := range []struct {
		release, title string
		want           bool
	}{
		{"Zorblat Reckoning A Special Look 2026 1080p WEB-DL-GRP", "Zorblat: Reckoning", true},
		{"Zorblat.Reckoning.2026.Teaser.1080p-GRP", "Zorblat: Reckoning", true},
		{"Zorblat.Reckoning.2026.Official.Trailer-GRP", "Zorblat: Reckoning", true},
		{"Saltwind Sneak Peek 2026", "Saltwind", true},
		{"The Making of Quillon 2019 1080p", "The Making of Quillon", false},
		{"Trailer.Park.Zorblats.2006.1080p", "Trailer Park Zorblats", false},
		{"Zorblat.Reckoning.2026.1080p.WEB-DL-GRP", "Zorblat: Reckoning", false},
		{"Zorblats (2009) The Ultimate Cut + Featurettes (1080p Bluray)", "Zorblats", false},
		{"Zorblats.2009.1080p.BluRay.with.Trailers-GRP", "Zorblats", false},
		{"Zorblats 2009 incl. Behind the Scenes and Deleted Scenes", "Zorblats", false},
		{"Zorblats 2009 Extended Edition Featurettes 1080p", "Zorblats", false},
		{"Zorblats (2026) Trailer 2 FS3D 1080p WEB-DL", "Zorblats", true},
		{"Zorblats Part Two (2024) Trailer 3 IMAX 1080p", "Zorblats Part Two", true},
		{"Zorblats 2026 Extended Trailer 1080p", "Zorblats", true},
	} {
		if got := releasename.NamesPromo(one.release, one.title); got != one.want {
			t.Errorf("NamesPromo(%q, %q) = %t", one.release, one.title, got)
		}
	}
}
