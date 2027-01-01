package titlekey

import "testing"

func TestFold(t *testing.T) {
	tests := []struct {
		name  string
		title string
		o     Options
		want  string
	}{
		{"compact folds accents", "Les Misérables", Compact, "lesmiserables"},
		{"compact spells ampersand", "Law & Order", Compact, "lawandorder"},
		{"compact drops apostrophes", "Straight A’s", Compact, "straightas"},
		{"compact keeps the article", "The Wire", Compact, "thewire"},
		{"words separates", "Spider-Man: Far From Home", Words, "spider man far from home"},
		{"words spells ampersand", "Rock&Roll", Words, "rock and roll"},
		{"words unfolds a ligature", "Straße Æon", Words, "strasse aeon"},
		{"words decomposed accent", "Beyoncé", Words, "beyonce"},
		{"article dropped", "The Example", WordsNoArticle, "example"},
		{"a lone article stays", "The", WordsNoArticle, "the"},
		{"capitals of a sign", "Quarry™", Words, "quarrytm"},
		{"an accent typed as apostrophe", "Don´t Tell", Words, "dont tell"},
		{"a letter apostrophe", "Shepʼs", Compact, "sheps"},
		{"a capital sharp s", "STRAẞE", Words, "strasse"},
		{"a dotted capital i", "İzmir", Words, "izmir"},
		{"empty", " - ", Words, ""},
	}
	for _, test := range tests {
		if got := Fold(test.title, test.o); got != test.want {
			t.Errorf("%s: Fold(%q) = %q, want %q", test.name, test.title, got, test.want)
		}
	}
}

func TestSameButForForm(t *testing.T) {
	for name, test := range map[string]struct {
		a, b string
		same bool
	}{
		"the movie":           {"Quarry Lane The Movie", "Quarry Lane", true},
		"a colon":             {"Quarry Lane: The Animated Series", "quarry lane", true},
		"both suffixed":       {"Quarry Lane: The Series", "Quarry Lane The Movie", true},
		"a plain difference":  {"Quarry Lane", "Quarry Lane Two", false},
		"movie as the name":   {"The Movie", "Quarry Lane", false},
		"not at the end":      {"The Series of Quarry", "Quarry", false},
		"movie without a the": {"Scary Movie", "Scary", false},
		"the movie mid-title": {"Quarry Lane The Movie Deep Water", "Quarry Lane: Deep Water", true},
		"another subtitle":    {"Quarry Lane The Movie Deep Water", "Quarry Lane: Dry Land", false},
	} {
		if got := SameButForForm(test.a, test.b); got != test.same {
			t.Errorf("%s: same = %t, want %t", name, got, test.same)
		}
	}
}

func TestLaterPartOfAnUnnumberedTitle(t *testing.T) {
	for name, want := range map[string]bool{
		"Harbour Lights Part 5":      true,
		"Harbour.Lights.Vol.2.1080p": true,
		"Harbour Lights Part 1":      false,
		"Harbour Lights Episode 5":   false,
		"Harbour Lights":             false,
		"Other Words Part 5":         false,
	} {
		if got := LaterPart(name, "Harbour Lights"); got != want {
			t.Errorf("LaterPart(%q) = %v, want %v", name, got, want)
		}
	}
	if LaterPart("Harbour Lights Part 5", "Harbour Lights Part 5") {
		t.Error("the numbered title itself was read as a later part")
	}
}
