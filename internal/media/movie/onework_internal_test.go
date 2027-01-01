package movie

import (
	"testing"

	"github.com/makearr/Solarr/internal/identify/parsemovie"
)

func TestGoesOn_ANameWithWordsNoTitleHas(t *testing.T) {
	film := Candidate{Title: "Zorblat: Reckoning", Year: 2026, Listed: []string{"Zorblat Untergang"}}
	for name, want := range map[string]bool{
		"Zorblat Reckoning A Special Look 2026 1080p WEB-DL-GRP": true,
		"Zorblat Reckoning Zorblat Untergang 2026 1080p-GRP":     false,
		"Zorblat Reckoning 2026 1080p-GRP":                       false,
		"Zorblat Reckoning (Short 2026) (2026)":                  false,
		"Studio Quill Zorblat Reckoning 2026 1080p-GRP":          false,
	} {
		info, _ := parsemovie.ParsePathAt(name+".mkv", 2027)
		if got := goesOn(film, info); got != want {
			t.Errorf("goesOn(%q) = %t", name, got)
		}
	}
}
