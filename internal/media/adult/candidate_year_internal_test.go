package adult

import "testing"

// A scene carries its date, or its year when the provider gives no more.
func TestIdentifications_CarryTitleAndDate(t *testing.T) {
	got := Resolver{}.identifications([]Candidate{
		{IDs: IDs{StashDB: "a"}, Title: "Invented", Date: "2011-02-03", Year: 2011}, {IDs: IDs{StashDB: "b"}, Title: "Invented", Year: 1984},
	})
	film := foundFilm{Title: "Invented", Scenes: []Candidate{{IDs: IDs{StashDB: "c"}, Date: "2001-01-01", Year: 2001}}}.identification()
	if len(got) != 2 || got[0].Dated() != "2011-02-03" || got[1].Dated() != "1984" || film.Dated() != "2001" {
		t.Errorf("candidates = %+v, film %+v", got, film)
	}
}
