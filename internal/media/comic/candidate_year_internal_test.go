package comic

import "testing"

// Comic series of one name are told apart by the year each candidate carries.
func TestIdentifications_CarryTitleAndYear(t *testing.T) {
	got := identifications([]Candidate{{Provider: "comicvine", ID: "1", Title: "Invented", Year: 1984}}, Evidence{}, nil)
	if len(got) != 1 || got[0].Parsed() != "Invented (1984)" || got[0].Dated() != "1984" {
		t.Errorf("candidates = %+v", got)
	}
}
