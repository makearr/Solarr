package parsebook_test

import (
	"testing"

	"github.com/makearr/Solarr/internal/identify/parsebook"
)

func TestNarrator(t *testing.T) {
	for name, want := range map[string]string{
		"Mara Quell - The Lantern Keeper (read by Tobin Reyes)": "Tobin Reyes",
		"Mara Quell - The Lantern Keeper, narrated by Ana Feld": "Ana Feld",
		"Mara.Quell.The.Lantern.Keeper.Gelesen.von.Ana.Feld":    "Ana Feld",
		"The Lantern Keeper {Tobin Reyes} [M4B]":                "Tobin Reyes",
		"Mara Quell - The Lantern Keeper (read by the author)":  "",
		"Mara Quell - The Narrator":                             "",
		"Mara Quell - Read by Moonlight":                        "",
		"Mara Quell - The Lantern Keeper":                       "",
		"The Lantern Keeper {2019}":                             "",
	} {
		if got := parsebook.Narrator(name); got != want {
			t.Errorf("Narrator(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestNamesNarrator(t *testing.T) {
	others := []string{"Mara Quell", "The Ballad of Ana Feld"}
	for _, c := range []struct {
		name, narrator string
		named          bool
	}{
		{"Mara Quell - The Lantern Keeper - Tobin Reyes [M4B]", "Tobin Reyes", true},
		{"Mara.Quell.The.Lantern.Keeper.Tobin.Reyes.M4B", "Tobin Reyes", true},
		{"Mara Quell - The Lantern Keeper (Reyes)", "Tobin Reyes", false},
		{"Mara Quell - The Lantern Keeper", "Tobin Reyes", false},
		{"Mara Quell - The Lantern Keeper", "Mara Quell", false},
		{"Mara Quell - The Lantern Keeper (read by Mara Quell)", "Mara Quell", true},
		{"Mara Quell - The Ballad of Ana Feld", "Ana Feld", false},
		{"Mara Quell - The Ballad of Ana Feld, read by Ana Feld", "Ana Feld", true},
		{"Mara Quell - The Lantern Keeper", "Keeper", false},
	} {
		if _, got := parsebook.NamesNarrator(c.name, []string{c.narrator}, others); got != c.named {
			t.Errorf("NamesNarrator(%q, %q) = %v", c.name, c.narrator, got)
		}
	}
}
