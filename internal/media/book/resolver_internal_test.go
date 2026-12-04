package book

import (
	"context"
	"testing"

	"github.com/makearr/Solarr/internal/identify/parsebook"
)

func TestYearsAgree(t *testing.T) {
	cases := []struct {
		name            string
		wanted, held    int
		audiobook, want bool
	}{
		{"ebook reprint decades later", 2019, 1962, false, false},
		{"ebook next year", 2020, 2019, false, true},
		{"ebook two years apart", 2021, 2019, false, false},
		{"ebook unknown file year", 0, 1962, false, true},
		{"ebook unknown held year", 2019, 0, false, true},
		{"audiobook recording year", 2019, 1962, true, true},
	}
	for _, c := range cases {
		if got := yearsAgree(c.wanted, c.held, c.audiobook); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestEmbeddedISBNAgrees_AnIsbnOfAnotherBookIsNotTrustedAndOneOfTheSameBookIs(t *testing.T) {
	asked := ""
	title := "Quiet Harbours: How Small Ferries Survive Hard Winters"
	resolver := Resolver{TitleOfIDs: func(_ context.Context, _ int64, ids IDs) (string, bool) {
		asked = ids.ISBN
		return title, title != ""
	}}
	named := parsebook.Info{Title: "The Lantern Keepers Almanac", Titles: []string{"Lantern Keepers Almanac"}}
	ids := IDs{ISBN: "9780000000002"}
	if resolver.embeddedISBNAgrees(t.Context(), 1, ids, named) || asked != ids.ISBN {
		t.Errorf("another book's isbn trusted (asked %q)", asked)
	}
	title = "The Lantern Keepers Almanac (Audiobook)"
	if !resolver.embeddedISBNAgrees(t.Context(), 1, ids, named) {
		t.Error("an isbn naming the same book was refused")
	}
	title = ""
	if !resolver.embeddedISBNAgrees(t.Context(), 1, ids, named) {
		t.Error("an isbn no provider answers for was refused; unknown trusts it")
	}
	title = "Anything"
	unbacked := parsebook.Info{Title: "Tagged Title", TitleUnbacked: true, NameTitles: []string{"Anything Goes"}}
	if !resolver.embeddedISBNAgrees(t.Context(), 1, ids, unbacked) {
		t.Error("an isbn agreeing with the name's own reading was refused")
	}
	if !resolver.embeddedISBNAgrees(t.Context(), 1, ids, parsebook.Info{}) {
		t.Error("a name that reads as nothing has nothing to disagree with")
	}
}

func TestSameShowTitle_ASeparatorTheFolderSpellsAnotherWayIsTheSameShow(t *testing.T) {
	for name, tc := range map[string]struct {
		listed, named string
		want          bool
	}{
		"colon against dash":   {"Daily News: The Evening Edition (Audio)", "Daily News - The Evening Edition (Audio)", true},
		"case and spacing":     {"Daily  News", "daily news", true},
		"another show":         {"Daily News: Morning", "Daily News - Evening", false},
		"same words reordered": {"News Daily", "Daily News", false},
	} {
		if got := sameShowTitle(tc.listed, tc.named); got != tc.want {
			t.Errorf("%s: sameShowTitle(%q, %q) = %v, want %v", name, tc.listed, tc.named, got, tc.want)
		}
	}
}
