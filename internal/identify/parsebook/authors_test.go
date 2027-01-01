package parsebook_test

import (
	"testing"

	"github.com/makearr/Solarr/internal/identify/parsebook"
)

func TestAuthorKey(t *testing.T) {
	for _, spellings := range [][]string{
		{"J. K. Quell", "JK Quell", "Quell, J.K.", "J K Quell"},
		{"Mara Quell", "Quell, Mara", "Mara Quell Jr.", "Mará Quell"},
		{"A. A. Quell", "AA Quell"},
	} {
		for _, other := range spellings[1:] {
			if got, want := parsebook.AuthorKey(other), parsebook.AuthorKey(spellings[0]); got != want {
				t.Errorf("AuthorKey(%q) = %q, want %q of %q", other, got, want, spellings[0])
			}
		}
	}
	if parsebook.AuthorKey("Jane Quell") == parsebook.AuthorKey("John Quell") {
		t.Error("two people share a key")
	}
}

func TestNamesAuthor_ReadsSuffixesAndShortSurnames(t *testing.T) {
	cases := []struct {
		words, author string
		want          bool
	}{
		{" mara quell ember roads ", "Mara Quell Jr.", true},
		{" mara le mot ember roads ", "Mara Le Mot", true},
		{" le mot mara k ember roads ", "Mara Le Mot", true},
		{" maraquell ember roads ", "Mara Quell", true},
		{" jk quell ember roads ", "J. K. Quell", true},
		{" a f kay ember roads ", "A.F. Kay", true},
		{" mot ember roads ", "Mara Le Mot", false},
		{" iron tide ", "Mara Quell", false},
	}
	for _, c := range cases {
		if got := parsebook.NamesAuthor(c.words, c.author); got != c.want {
			t.Errorf("NamesAuthor(%q, %q) = %v, want %v", c.words, c.author, got, c.want)
		}
	}
}

func TestOtherAuthor(t *testing.T) {
	cases := []struct {
		name, title string
		authors     []string
		want        bool
	}{
		{"Brian Quell - Ember Roads (epub)", "Ember Roads", []string{"Mara Quell"}, true},
		{"Mara K. Quell - Ember Roads (epub)", "Ember Roads", []string{"Mara Quell"}, false},
		{"Owen M. Quell - Ember Roads", "Ember Roads", []string{"Mara Quell"}, true},
		{"K. Quell - Ember Roads", "Ember Roads", []string{"Mara Quell"}, true},
		{"M. Quell - Ember Roads", "Ember Roads", []string{"Mara Quell"}, false},
		{"Quell, Mara - Ember Roads", "Ember Roads", []string{"Mara Quell"}, false},
		{"Quell - Ember Roads", "Ember Roads", []string{"Mara Quell"}, false},
		{"Ember Roads Quell epub", "Ember Roads", []string{"Mara Quell"}, false},
		{"Ember.Roads.Brian.Quell.epub", "Ember Roads", []string{"Mara Quell"}, false},
		{"Brian Quell, Mara Quell - Ember Roads", "Ember Roads", []string{"Mara Quell"}, false},
		{"Brian Quell - Ember Roads", "Ember Roads", []string{"Mara Quell", "Brian Quell"}, false},
		{"Tobin Reyes - Ember Roads", "Ember Roads", []string{"Mara Quell"}, false},
		{"Mara and Brian Quell - Ember Roads", "Ember Roads", []string{"Mara Quell"}, false},
		{"Narrated Mara Quell - Ember Roads", "Ember Roads", []string{"Mara Quell"}, false},
		{"Ember Quell - Ember Roads", "Ember Roads", []string{"Mara Quell"}, false},
		{"Old Salt Marsh Quell - Ember Roads", "Ember Roads", []string{"Mara Quell"}, false},
		{"Dr Quell - Ember Roads", "Ember Roads", []string{"Mara Quell"}, false},
		{"Maria Quell Ember Roads - Quell", "Ember Roads", []string{"Mara Quell"}, false},
		{"J.R.Quell - Ember Roads", "Ember Roads", []string{"John Ronald Quell"}, false},
		{"Quell - The House of Quell", "The House of Quell", []string{"Mara Quell"}, false},
	}
	for _, c := range cases {
		if got := parsebook.OtherAuthor(c.name, c.title, c.authors); got != c.want {
			t.Errorf("OtherAuthor(%q, %q, %v) = %v, want %v", c.name, c.title, c.authors, got, c.want)
		}
	}
}
