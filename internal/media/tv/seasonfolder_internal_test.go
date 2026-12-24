package tv

import (
	"testing"
)

func TestTheSeriesFolderIsTheOneAboveASeasonFolder(t *testing.T) {
	own := Naming{Formats: map[string]string{SlotSeasonFolder: "Part {season:00} - {Series Title}", SlotSpecialsFolder: "Extras"}}
	for _, test := range []struct{ name, rel, usual, own string }{
		{"usual name", "Example Show/Season 1/e.mkv", "Example Show", "Example Show"},
		{"other language", "Example Show/Staffel 02/e.mkv", "Example Show", "Example Show"},
		{"short name", "Example Show/S01/e.mkv", "Example Show", "Example Show"},
		{"no season folder", "Example Show/e.mkv", "Example Show", "Example Show"},
		{"the library's own format", "Example Show/Part 01 - Example Show/e.mkv", "Example Show/Part 01 - Example Show", "Example Show"},
		{"the library's own specials", "Example Show/Extras/e.mkv", "Example Show/Extras", "Example Show"},
		{"a series called like the format", "Extras/e.mkv", "Extras", "Extras"},
		{"straight in the root", "Season 1/e.mkv", ".", "."},
	} {
		if got := seriesFolderOf(test.rel); got != test.usual {
			t.Errorf("%s: usual = %q, want %q", test.name, got, test.usual)
		}
		if got := own.SeriesFolders()(test.rel); got != test.own {
			t.Errorf("%s: with the library's format = %q, want %q", test.name, got, test.own)
		}
	}
}

func TestAHeldSeriesWithItsOwnSeasonFoldersTakesANewSeasonBesideThem(t *testing.T) {
	seriesOf := Naming{Formats: map[string]string{SlotSeasonFolder: "Part {season:00}"}}.SeriesFolders()
	home := seriesOf("Example Show {tvdb-7}/Part 01/e.mkv")
	if got, want := inSeriesHome("Example Show/Part 02/e.mkv", home, seriesOf), "Example Show {tvdb-7}/Part 02/e.mkv"; got != want {
		t.Errorf("placed at %q, want %q", got, want)
	}
}
