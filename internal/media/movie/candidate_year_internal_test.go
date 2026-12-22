package movie

import "testing"

// Films of one name are told apart by the year each candidate carries.
func TestIdentifications_CarryTitleAndYear(t *testing.T) {
	got := identifications([]Candidate{{TMDBID: 1, Title: "Invented", Year: 1984}, {TMDBID: 2, Title: "Invented", Year: 2011}, {TMDBID: 3, Title: "Invented"}})
	for index, want := range []string{"1984", "2011", ""} {
		if got[index].Parsed() != "Invented" || got[index].Dated() != want {
			t.Errorf("candidate %d = %q %q, want Invented %q", index, got[index].Parsed(), got[index].Dated(), want)
		}
	}
}
