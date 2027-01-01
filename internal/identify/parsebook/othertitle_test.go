package parsebook

import "testing"

func TestNamesOtherTitle(t *testing.T) {
	authors := []string{"Mara Quell"}
	others := []string{"EYE", "Ember Roads", "The Salt Road", "Winter Light", "1984", "Love", "Ash", "Harbor", "Quell", "Nightfall"}
	own := []string{"The Glass Orchard", "Ash and Harbor", "A Tale of Love, Loss and Rain", "Ember Roads"}
	kept := []string{
		"Mara Quell - The Glass Orchard",
		"Mara Quell - The Glass Orchard (epub)",
		// The wanted book's series, in every order.
		"Mara Quell - Ember Roads - The Glass Orchard",
		"Ember Roads - Mara Quell - The Glass Orchard",
		"The Glass Orchard - Ember Roads - Mara Quell",
		"Mara Quell - The Glass Orchard - Ember Roads Series",
		// A series nobody told of, said by the number beside it.
		"Mara Quell - Nightfall - 02 - The Glass Orchard",
		"Mara Quell - Nightfall - Book 2 - The Glass Orchard",
		// Part of the wanted title, a subtitle or an alias of it.
		"Mara Quell - Ash - Ash and Harbor",
		"Mara Quell - A Tale of Love, Loss and Rain",
		"Quell, Mara - The Glass Orchard",
		"Mara Quell - 1984 - The Glass Orchard",
		"Mara.Quell.The.Glass.Orchard.2019.EPUB-EYE",
		"Mara Quell - The Glass Orchard - The Salt Roads of Nowhere",
		"Mara Quell - Winter-Light Edition - The Glass Orchard",
		"Mara Quell - The Glass Orchard [English] unabridged",
	}
	for _, name := range kept {
		if NamesOtherTitle(name, own, others, authors) {
			t.Errorf("%q refused", name)
		}
	}
	refused := []string{
		"Mara Quell - The Glass Orchard EYE - EYE - File 1 of 1 - yEnc",
		"Mara Quell - The Glass Orchard - The Salt Road",
		"The Salt Road - Mara Quell - The Glass Orchard",
		"Mara Quell - Winter Light (The Glass Orchard)",
		"Mara_Quell-The_Salt_Road-The_Glass_Orchard-2019-GRP",
		"Mara Quell - The Glass Orchard / Winter Light",
	}
	for _, name := range refused {
		if !NamesOtherTitle(name, own, others, authors) {
			t.Errorf("%q accepted", name)
		}
	}
}
