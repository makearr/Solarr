package parsebook_test

import (
	"testing"

	"github.com/makearr/Solarr/internal/identify/parsebook"
)

func TestOtherVolume(t *testing.T) {
	cases := []struct {
		name, title, position string
		want                  bool
	}{
		{"Mara Quell - Ember Roads 3 - Iron Tide", "Ember Roads", "1", true},
		{"Mara Quell - Ember Roads 06.2 - Teil 2", "Ember Roads", "1", true},
		{"Mara.Quell.Ember.Roads.Book.2.epub", "Ember Roads", "", true},
		{"Mara Quell - Code Ember 2", "Code Ember", "", true},
		{"Ember Roads 17: A Tale by Mara Quell", "Ember Roads", "16", true},
		{"Mara Quell - Ember Roads 3", "Ember Roads", "3", false},
		{"Mara Quell - Ember Roads 1", "Ember Roads", "", false},
		{"Mara Quell - Ember Roads 64 kbps", "Ember Roads", "", false},
		{"Mara Quell - Ember Roads 2 CDs", "Ember Roads", "", false},
		{"Mara Quell - Ember Roads (06)", "Ember Roads", "", false},
		{"Mara Quell - Ember Roads - 07", "Ember Roads", "", false},
		{"Mara Quell - Ember Roads 2019", "Ember Roads", "", false},
		{"Mara Quell - Ember 451", "Ember", "", false},
		{"Mara Quell - Ember Roads 12", "Ember Roads 12", "", false},
		{"Mara Quell - Ember Roads Part 2", "Ember Roads", "", false},
		{"Mara Quell - Ember Roads (Book 4 of 5)", "Ember Roads", "4", false},
	}
	for _, c := range cases {
		if got := parsebook.OtherVolume(c.name, []string{c.title}, c.position); got != c.want {
			t.Errorf("OtherVolume(%q, %q, %q) = %v, want %v", c.name, c.title, c.position, got, c.want)
		}
	}
}

func TestNamesSibling(t *testing.T) {
	others := []string{"Ember Messiah", "Ember (Illustrated Edition)", "Ember: A Novel", "If It Smoulders", "Ember",
		"Ember Mara Quell", "Ember Book 1", "Ember (Northlight Classics)", "Ember, or The Cold Hearth", "God Queen of Ember", "The Ember Cycle"}
	cases := []struct {
		name, title string
		want        bool
	}{
		{"Mara Quell - Ember Messiah (epub)", "Ember", true},
		{"Mara Quell - If It Smoulders", "It", true},
		{"Mara Quell - Ember (epub)", "Ember", false},
		{"Mara Quell - Ember Illustrated Edition", "Ember", false},
		{"Mara Quell - Ember A Novel", "Ember", false},
		{"Mara Quell - Ember Messiah", "Ember Messiah", false},
		{"Mara Quell - Ember Roads", "Ember", false},
		{"Quell Mara - Ember 1: God Queen of Ember", "Ember", true},
		{"Mara Quell - God Queen of Ember (Ember Cycle 4)", "Ember", true},
		{"Mara Quell - Ember Mara Quell", "Ember", false},
		{"Mara Quell - Ember Book 1", "Ember", false},
		{"Mara Quell - Ember Northlight Classics", "Ember", false},
		{"Mara Quell - Ember, or The Cold Hearth", "Ember", false},
		{"Mara Quell - Ember (The Ember Cycle 1)", "Ember", false},
		{"Mara Quell - Ember [Ember Cycle, Book 1] (epub)", "Ember", false},
	}
	for _, c := range cases {
		if got := parsebook.NamesSibling(c.name, []string{c.title}, others, []string{"Mara Quell"}); got != c.want {
			t.Errorf("NamesSibling(%q, %q) = %v, want %v", c.name, c.title, got, c.want)
		}
	}
}
