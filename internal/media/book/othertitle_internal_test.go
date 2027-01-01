package book

import (
	"testing"

	"github.com/makearr/Solarr/internal/media/works"
)

func TestAnotherTitleOfTheAuthorInAFieldIsNotTheBook(t *testing.T) {
	w := wanted{title: "The Glass Orchard", authors: []string{"Mara Quell"}, series: "Ember Roads", others: []string{"Ember Roads", "The Salt Road"}}
	for name, refused := range map[string]bool{
		"Mara Quell - The Salt Road - The Glass Orchard":     true,
		"Mara Quell - Ember Roads - The Glass Orchard":       false,
		"Mara Quell - The Glass Orchard - Ember Roads [m4b]": false,
	} {
		if got := w.othersRefused(works.Release{}, name).Plausible != nil; got != refused {
			t.Errorf("%q refused %v", name, got)
		}
	}
}
