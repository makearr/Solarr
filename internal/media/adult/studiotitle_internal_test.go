package adult

import (
	"testing"

	"github.com/makearr/Solarr/internal/identify/parseadult"
)

func TestStudioBeforeTheTitle(t *testing.T) {
	scene := func(id, studio, title string, performers ...string) Candidate {
		return Candidate{IDs: IDs{StashDB: id}, Studio: studio, Title: title, Performers: performers}
	}
	held := []Candidate{
		scene("1", "Harbour Lane", "The Lantern Night", "Mira Vale"),
		scene("2", "Other House", "The Lantern Night", "Ada Stone"),
		scene("3", "Harbour Lane", "Mira Vale", "Mira Vale"),
	}
	for title, want := range map[string]string{
		"Harbour Lane - The Lantern Night": "1",
		"Harbour Lane - Mira Vale":         "",
		"Unknown - The Lantern Night":      "",
	} {
		pick, _, found := pickCandidate(held, parseadult.Info{Title: title})
		if got := pick.IDs.StashDB; got != want || found != (want != "") {
			t.Errorf("%s: picked %q, %v; want %q", title, got, found, want)
		}
	}
}
