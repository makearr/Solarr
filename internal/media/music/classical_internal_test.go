package music

import (
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
)

func TestParseMovement_ReadsAWorkAndMovementOutOfATitle(t *testing.T) {
	for title, want := range map[string]library.RecordingWork{
		"Lantern Suite no. 5 in C minor, op. 67: I. Allegro con brio": {Work: "Lantern Suite no. 5 in C minor, op. 67", Number: 1, Movement: "Allegro con brio"},
		"Harbour Mass – XIV. Agnus Dei":                               {Work: "Harbour Mass", Number: 14, Movement: "Agnus Dei"},
		"Tides: an Overture":                                          {},
		"Salt Index - IIII. x":                                        {},
		"Mr. Vakor":                                                   {},
	} {
		got, found := parseMovement(title)
		if got != want || found != (want.Work != "") {
			t.Errorf("parseMovement(%q) = %+v, %v; want %+v", title, got, found, want)
		}
	}
}

func TestClassicalApplies(t *testing.T) {
	for _, c := range []struct {
		mode, genres string
		want         bool
	}{
		{"auto", "rock; Classical", true}, {"auto", "modern classical", true}, {"auto", "Romantic", true},
		{"auto", "rock opera", false}, {"auto", "neoclassical metal", false}, {"auto", "", false},
		{"on", "", true}, {"off", "classical", false}, {"", "classical", false},
	} {
		if got := classicalApplies(c.mode, c.genres); got != c.want {
			t.Errorf("classicalApplies(%q, %q) = %v", c.mode, c.genres, got)
		}
	}
}
