package library_test

import (
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
)

func TestSortTitleIn(t *testing.T) {
	for _, c := range []struct{ title, written, want string }{
		{"The Lantern", "", "lantern"},
		{"A Lantern", "en", "lantern"},
		{"Die Laterne", "", "die laterne"},
		{"Die Laterne", "de", "laterne"},
		{"Die Laterne", "deu", "laterne"},
		{"An die Laterne", "de", "an die laterne"},
		{"The Lantern", "de", "lantern"},
		{"L'Ambre", "fr", "ambre"},
		{"I Am the Lantern", "en", "i am the lantern"},
		{"I fari", "it", "fari"},
		{"A Lanterna", "pt", "lanterna"},
		{"A Lantern", "xx", "lantern"},
		{"Die", "de", "die"},
		{"The", "", "the"},
	} {
		if got := library.SortTitleIn(c.title, c.written); got != c.want {
			t.Errorf("SortTitleIn(%q, %q) = %q, want %q", c.title, c.written, got, c.want)
		}
	}
}

func TestAuthorSort(t *testing.T) {
	for name, want := range map[string]string{
		"Mara Quell":            "Quell, Mara",
		"Quell, Mara":           "Quell, Mara",
		"Madonna":               "Madonna",
		"John Quell Jr.":        "Quell, John Jr.",
		"John Quell, Jr.":       "Quell, John Jr.",
		"John Quell III":        "Quell, John III",
		"Dr. Mara Quell PhD":    "Quell, Mara PhD",
		"Ludwig van Marrow":     "van Marrow, Ludwig",
		"Ursula K. Le Quell":    "Le Quell, Ursula K.",
		"Anna von der Marrow":   "von der Marrow, Anna",
		"Van Marrow":            "Marrow, Van",
		"The Quell Institute":   "The Quell Institute",
		"Mara Quell and Others": "Mara Quell and Others",
		"":                      "",
	} {
		if got := library.AuthorSort(name); got != want {
			t.Errorf("AuthorSort(%q) = %q, want %q", name, got, want)
		}
	}
}
