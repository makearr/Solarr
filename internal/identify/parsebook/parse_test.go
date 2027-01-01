package parsebook_test

import (
	"reflect"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/identify/parsebook"
)

func TestParsePath_AFolderBelowAnAuthorIsATitleWithItsSubtitle(t *testing.T) {
	got, ok := parsebook.ParsePath("Mara Quell/The Lantern Keeper - A Novel/01.mp3", true)
	want := parsebook.Info{Author: "Mara Quell", Title: "The Lantern Keeper", Titles: []string{"The Lantern Keeper", "The Lantern Keeper - A Novel", "A Novel"}, Formats: []string{"mp3"}}
	if !ok || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestParse_ATitleThatStartsWithANumberKeepsItAsAReading(t *testing.T) {
	got, ok := parsebook.Parse("Mara Quell - 9 from the Lantern Worlds.epub")
	if !ok || got.Title != "from the Lantern Worlds" || !slices.Contains(got.Titles, "9 from the Lantern Worlds") {
		t.Errorf("got %+v", got)
	}
}

func TestParse_ReadsTheShapesReleasesUse(t *testing.T) {
	cases := []struct {
		name string
		want parsebook.Info
	}{
		{"Mara Quell - The Lantern Keeper (1987) [EPUB]", parsebook.Info{
			Author: "Mara Quell", Title: "The Lantern Keeper", Titles: []string{"The Lantern Keeper"}, Year: 1987, Formats: []string{"epub"}}},
		{"The Lantern Keeper by Mara Quell (Retail) (azw3)", parsebook.Info{
			Author: "Mara Quell", Title: "The Lantern Keeper", Titles: []string{"The Lantern Keeper"}, Formats: []string{"azw3"}, Retail: true}},
		{"Mara.Quell.The.Lantern.Keeper.2015.Unabridged.M4B.64k-GROUP", parsebook.Info{
			Title: "Mara Quell The Lantern Keeper", Titles: []string{"Mara Quell The Lantern Keeper"}, Year: 2015, Formats: []string{"m4b"},
			BitrateKbps: 64, Unabridged: true, ReleaseGroup: "GROUP"}},
		{"Mara Quell - The Lantern Cycle 02 - Ember Roads.epub", parsebook.Info{
			Author: "Mara Quell", Title: "Ember Roads", Titles: []string{"Ember Roads", "The Lantern Cycle 02 - Ember Roads"}, Formats: []string{"epub"}}},
		{"Mara Quell - The Lantern Keeper - A Novel.epub", parsebook.Info{
			Author: "Mara Quell", Title: "A Novel", Titles: []string{"A Novel", "The Lantern Keeper - A Novel", "The Lantern Keeper"}, Formats: []string{"epub"}}},
		{"Mara Quell - Night Ferries: A Novel - 9780000000002 [PDF]", parsebook.Info{
			Author: "Mara Quell", Title: "Night Ferries: A Novel", Titles: []string{"Night Ferries: A Novel", "Night Ferries"},
			Formats: []string{"pdf"}, ISBN: "9780000000002"}},
	}
	for _, c := range cases {
		got, ok := parsebook.Parse(c.name)
		if !ok {
			t.Errorf("%q did not parse", c.name)
			continue
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q\n got %+v\nwant %+v", c.name, got, c.want)
		}
	}
}

func TestParsePath_AnAudiobookIsItsFolderAndItsAuthorTheOneAbove(t *testing.T) {
	got, ok := parsebook.ParsePath("Mara Quell/The Lantern Keeper (2015)/01 - Chapter One.mp3", true)
	if !ok || got.Author != "Mara Quell" || got.Title != "The Lantern Keeper" || got.Year != 2015 || got.Formats[0] != "mp3" {
		t.Errorf("got %+v", got)
	}
	got, ok = parsebook.ParsePath("Mara Quell/The Lantern Keeper/Mara Quell - The Lantern Keeper.epub", false)
	if !ok || got.Author != "Mara Quell" || got.Title != "The Lantern Keeper" {
		t.Errorf("got %+v", got)
	}
	got, _ = parsebook.ParsePath("Mara Quell/Ember Roads.epub", false)
	if got.Author != "Mara Quell" || got.Title != "Ember Roads" {
		t.Errorf("a file without an author takes its folder's: %+v", got)
	}
}

func TestNames_AnAuthorInAnotherScriptDoesNotVetoTheTitle(t *testing.T) {
	cases := []struct {
		name    string
		authors []string
		want    bool
	}{
		{"Liu Cixin - The Dark Forest [EPUB]", []string{"刘慈欣"}, true},
		{"The Dark Forest [EPUB]", []string{"刘慈欣"}, true},
		{"Liu Cixin - Ember Roads [EPUB]", []string{"刘慈欣"}, false},
		{"Tobin Reyes - The Dark Forest", []string{"Mara Quell"}, false},
		{"Лю Цысинь - The Dark Forest", []string{"刘慈欣"}, true},
	}
	for _, c := range cases {
		if got := parsebook.Names(c.name, "The Dark Forest", c.authors); got != c.want {
			t.Errorf("Names(%q, %v) = %v, want %v", c.name, c.authors, got, c.want)
		}
	}
}

func TestNames_HoldsANameAgainstTheWantedBook(t *testing.T) {
	authors := []string{"Mara Quell"}
	cases := []struct {
		name string
		want bool
	}{
		{"Mara Quell - The Lantern Keeper (1987) [EPUB]", true},
		{"Quell, Mara - The Lantern Keeper", true},
		{"Mara.Quell.The.Lantern.Keeper.2015.Unabridged.M4B-GROUP", true},
		{"The Lantern Keeper: A Novel by M. Quell", true},
		{"Tobin Reyes - The Lantern Keeper", false},
		{"Mara Quell - The Lantern Keepers Daughter", false},
		{"Mara Quell - Ember Roads", false},
	}
	for _, c := range cases {
		if got := parsebook.Names(c.name, "The Lantern Keeper", authors); got != c.want {
			t.Errorf("Names(%q) = %v, want %v", c.name, got, c.want)
		}
	}
	if !parsebook.Names("Night Ferries [epub]", "Night Ferries: A Novel", nil) {
		t.Error("a title before its subtitle, with no author known, should name the book")
	}
}

func TestParse_ABracketedTenDigitIDIsTheASINOfAnOlderBook(t *testing.T) {
	got, ok := parsebook.Parse("Mara Quell - The Lantern Keeper (2021-04-15) [1781105421]")
	if !ok || got.ASIN != "1781105421" || got.Title != "The Lantern Keeper" {
		t.Errorf("got %+v", got)
	}
	if got, _ := parsebook.Parse("Mara Quell - The Lantern Keeper 1781105421"); got.ASIN != "" {
		t.Errorf("an unbracketed number was taken as an ASIN: %+v", got)
	}
}

func TestParsePath_ABindingAfterTheTitleIsNotPartOfIt(t *testing.T) {
	got, ok := parsebook.ParsePath("Mara Quell/The Last Lantern (A Novel of the Keepers) Hardcover Edition/Mara Quell - The Last Lantern (A Novel of the Keepers) Hardcover Edition.epub", false)
	if !ok || got.Title != "The Last Lantern" || got.Author != "Mara Quell" {
		t.Errorf("got %+v", got)
	}
}

func TestParse_AnOpenLibraryExportNameLosesItsDateAndEdition(t *testing.T) {
	got, ok := parsebook.Parse("The Lantern Keeper, Fast and Slow by Quell, Mara on 02+04+2013 unknown edition")
	if !ok || got.Title != "The Lantern Keeper, Fast and Slow" || got.Author != "Quell, Mara" {
		t.Errorf("got %+v", got)
	}
}

func TestParsePath_ACalibreFileNameIsTitleThenAuthor(t *testing.T) {
	got, ok := parsebook.ParsePath("Mara Quell/The Lantern Keeper (12)/The Lantern Keeper - Mara Quell.epub", false)
	if !ok || got.Title != "The Lantern Keeper" || got.Author != "Mara Quell" {
		t.Errorf("calibre: %+v ok=%v", got, ok)
	}
	got, ok = parsebook.ParsePath("Mara Quell/The Lantern Keeper/Mara Quell - The Lantern Keeper.epub", false)
	if !ok || got.Title != "The Lantern Keeper" || got.Author != "Mara Quell" {
		t.Errorf("author - title: %+v ok=%v", got, ok)
	}
	got, ok = parsebook.ParsePath("Books/Mara Quell - The Lantern Keeper.epub", false)
	if !ok || got.Title != "The Lantern Keeper" || got.Author != "Mara Quell" {
		t.Errorf("flat: %+v ok=%v", got, ok)
	}
}

func TestParse_ATitleMayBeAYear(t *testing.T) {
	for name, want := range map[string]parsebook.Info{
		"2031":               {Title: "2031", Titles: []string{"2031"}},
		"2031 by Mara Quell": {Author: "Mara Quell", Title: "2031", Titles: []string{"2031"}},
		"Mara Quell - 2031":  {Title: "Mara Quell", Titles: []string{"Mara Quell", "2031"}, Year: 2031},
		"2031 A Lantern":     {Title: "A Lantern", Titles: []string{"A Lantern", "2031 A Lantern"}, Year: 2031},
		"2031 (1949)":        {Title: "2031", Titles: []string{"2031"}, Year: 1949},
	} {
		if got, ok := parsebook.Parse(name); !ok || !reflect.DeepEqual(got, want) {
			t.Errorf("%q: %+v, %v; want %+v", name, got, ok, want)
		}
	}
	for file, byFolder := range map[string]bool{
		"Mara Quell/2031/Mara Quell - 2031.epub": false, "Mara Quell/2031 (12)/2031 - Mara Quell.epub": false, "Mara Quell/2031/01.mp3": true,
	} {
		if got, ok := parsebook.ParsePath(file, byFolder); !ok || got.Author != "Mara Quell" || got.Title != "2031" || got.Year != 0 {
			t.Errorf("%q: %+v, %v", file, got, ok)
		}
	}
	if got, _ := parsebook.ParsePath("Mara Quell/The Lantern/The Lantern - 2031.epub", false); got.Title != "The Lantern" || got.Year != 2031 {
		t.Errorf("a title with its year: %+v", got)
	}
}

func TestNames_AnotherPartOfTheSeriesIsAnotherBook(t *testing.T) {
	for _, c := range []struct {
		name, title string
		want        bool
	}{
		{"Mara Quell - Harbour Tales, Book 3 [M4B]", "Harbour Tales, Book 2", false},
		{"Mara Quell - Harbour Tales, Book 2 [M4B]", "Harbour Tales, Book 2", true},
		{"Mara Quell - Ember Roads: Year One (2 of 3)", "Ember Roads: Year One (1 of 3)", false},
		{"Mara Quell - Ember Roads Part 1", "Ember Roads", true},
	} {
		if got := parsebook.Names(c.name, c.title, []string{"Mara Quell"}); got != c.want {
			t.Errorf("Names(%q, %q) = %v, want %v", c.name, c.title, got, c.want)
		}
	}
}

func TestNames_AnotherBookOfTheSeriesBeforeTheColonIsNotTheBook(t *testing.T) {
	for _, c := range []struct {
		name, title string
		want        bool
	}{
		{"Mara Quell - Ember Roads: Flame (2020) [M4B]", "Ember Roads: Inferno", false},
		{"Mara Quell - Ember Roads: Inferno (2020) [M4B]", "Ember Roads: Inferno", true},
		{"Mara Quell - Ember Roads [EPUB]", "Ember Roads: Inferno", true},
		{"Mara Quell - Ember Roads: A Novel", "Ember Roads: The Inferno Years", true},
		{"Mara Quell - Ember Roads: Flame", "Ember Roads: A Novel", true},
	} {
		if got := parsebook.Names(c.name, c.title, []string{"Mara Quell"}); got != c.want {
			t.Errorf("Names(%q, %q) = %v, want %v", c.name, c.title, got, c.want)
		}
	}
}

func TestABookFileNamedByANumberIsReadByItsFolders(t *testing.T) {
	info, ok := parsebook.ParsePath("Ada Quill/07 - The Quiet Pier/01.epub", false)
	if !ok || info.Author != "Ada Quill" || !slices.Contains(info.Titles, "The Quiet Pier") {
		t.Errorf("read %q by %q, %v", info.Title, info.Author, ok)
	}
	// With one folder only, the folder is the author's, as for any book file.
	if info, _ = parsebook.ParsePath("Ada Quill/01.epub", false); info.Author != "Ada Quill" || info.Title != "01" {
		t.Errorf("read %q by %q under a lone folder", info.Title, info.Author)
	}
}

func TestAHigherNumberInASeriesFolderIsNotTheFoldersTitle(t *testing.T) {
	if info, _ := parsebook.ParsePath("Ada Quill/Harbour Cycle/02.epub", false); info.Title == "Harbour Cycle" {
		t.Errorf("a second book was read as %q", info.Title)
	}
}

func TestParsePath_ADiscFolderIsNotTheBook(t *testing.T) {
	cases := []struct{ path, author, title string }{
		{"Mara Quell/The Lantern Keeper/CD1/01.mp3", "Mara Quell", "The Lantern Keeper"},
		{"Mara Quell/The Lantern Keeper/Disc 2 - Part Two/01.mp3", "Mara Quell", "The Lantern Keeper"},
		{"Mara Quell/Ember Roads/Volume 2/01.mp3", "Mara Quell", "Volume 2"},
		{"Mara Quell/01 - The Lantern Keeper/01.mp3", "Mara Quell", "The Lantern Keeper"},
		{"Mara Quell/Ember Roads/01. The Lantern Keeper/01.mp3", "Mara Quell", "The Lantern Keeper"},
		{"Mara Quell/Ember Roads/01 - The Lantern Keeper/CD 1/01.mp3", "Mara Quell", "The Lantern Keeper"},
	}
	for _, c := range cases {
		got, ok := parsebook.ParsePath(c.path, true)
		if !ok || got.Author != c.author || got.Title != c.title {
			t.Errorf("ParsePath(%q) = %q by %q, want %q by %q", c.path, got.Title, got.Author, c.title, c.author)
		}
	}
}

func TestNames_ATitleWrittenAnotherWay(t *testing.T) {
	cases := []struct {
		name, title string
		want        bool
	}{
		{"Mara Quell - Ember Roads Book Two (epub)", "Ember Roads Book 2", true},
		{"Mara Quell - Ember Roads Pt. II", "Ember Roads Part 2", true},
		{"Mara.Quell.L.Amber.2018.EPUB-GRP", "L'Amber", true},
		{"Mara Quell - Rainbow Tide [EPUB]", "Mara Quell's Rainbow Tide", true},
		{"Mara Quell - Rainbow Tide [EPUB]", "Noah's Rainbow Tide", false},
		{"Mara Quell - Das Parfuem", "Das Parfüm", true},
		{"Mara Quell - Ember Roads Book 3", "Ember Roads Book 2", false},
	}
	for _, c := range cases {
		if got := parsebook.Names(c.name, c.title, []string{"Mara Quell"}); got != c.want {
			t.Errorf("Names(%q, %q) = %v, want %v", c.name, c.title, got, c.want)
		}
	}
}

func TestParse_SceneHyphensISBNAndPostedFiles(t *testing.T) {
	cases := []struct{ name, author, title, isbn string }{
		{"Mara_Quell-Ember_Roads-AUDIOBOOK-WEB-DE-2020-GRP", "Mara Quell", "Ember Roads", ""},
		{"Mara.Quell-Ember.Roads-Iron-Tide-WEB-2016-WALKMAN", "Mara Quell", "Ember Roads Iron Tide", ""},
		{"Mara Quell - Ember Roads 978-0-306-40615-7 (epub)", "Mara Quell", "Ember Roads", "9780306406157"},
		{"Mara Quell - Ember Roads ISBN 0-306-40615-2", "Mara Quell", "Ember Roads", "9780306406157"},
		{"Mara Quell - Ember Roads 0-306-40615-2", "Mara Quell", "Ember Roads", "9780306406157"},
		{`[01/45] - "Mara Quell - Ember Roads.part01.rar" yEnc (1/200)`, "Mara Quell", "Ember Roads", ""},
	}
	for _, c := range cases {
		got, ok := parsebook.Parse(c.name)
		if !ok || got.Author != c.author || got.Title != c.title || got.ISBN != c.isbn {
			t.Errorf("Parse(%q) = %q by %q isbn %q, want %q by %q %q", c.name, got.Title, got.Author, got.ISBN, c.title, c.author, c.isbn)
		}
	}
	// A wrong check digit is a number, not an ISBN.
	if got, _ := parsebook.Parse("Mara Quell - Ember Roads 9780306406158"); got.ISBN != "" {
		t.Errorf("read %q as an ISBN", got.ISBN)
	}
}
