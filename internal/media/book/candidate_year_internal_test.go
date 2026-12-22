package book

import "testing"

// Books of one name are told apart by the year each candidate carries.
func TestIdentifications_CarryTitleAndYear(t *testing.T) {
	got := Resolver{Service: Service{Format: Ebook}}.identifications(
		[]Candidate{{IDs: IDs{OpenLibrary: "OL1W"}, Title: "Invented", Year: 1984}, {IDs: IDs{OpenLibrary: "OL2W"}, Title: "Invented", Year: 2011}}, "")
	if len(got) != 2 || got[0].Parsed() != "Invented" || got[0].Dated() != "1984" || got[1].Dated() != "2011" {
		t.Errorf("candidates = %+v", got)
	}
}
