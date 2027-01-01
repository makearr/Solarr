package parsebook_test

import (
	"testing"

	"github.com/makearr/Solarr/internal/identify/parsebook"
)

func TestNotTheBook(t *testing.T) {
	cases := []struct{ name, title, want string }{
		{"Mara Quell - Ember Roads Series - Books 1 - 4", "Ember Roads", "pack"},
		{"Mara Quell - Ember Roads and Iron Tide Book 1 and 2", "Ember Roads", "pack"},
		{"Mara Quell - Ember Roads Tetralogy", "Ember Roads", "pack"},
		{"Mara Quell - Ember Roads Trilogy [EPUB]", "Ember Roads", "pack"},
		{"Mara Quell - [Tide Saga 01-03] - Ember Roads; Iron Tide; Salt Hall", "Ember Roads", "pack"},
		{"Mara Quell - Three Thrillers (Salt Hall; Iron Tide; Ember Roads) (epub)", "Ember Roads", "pack"},
		{"Mara Quell - Ember Roads 1-7 [MP3]", "Ember Roads", "pack"},
		{"Mara Quell - Ember Roads Series 1-7 (epub)", "Ember Roads", "pack"},
		{"Mara Quell - Ember Roads (3 Books) (epub)", "Ember Roads", "pack"},
		{"Mara Quell - Complete Ember Roads Collection", "Ember Roads", "pack"},
		{"Mara Quell - Ember Roads Omnibus", "Ember Roads", "pack"},
		{"Mara Quell - Ember Roads Box Set", "Ember Roads", "pack"},
		{"Mara Quell - Ember Roads Part 03 of 41 m4b", "Ember Roads", "fragment"},
		{"Mara Quell - Ember Roads Disc 1 of 15", "Ember Roads", "fragment"},
		{"Mara Quell - Ember Roads MP3 - CD 2", "Ember Roads", "fragment"},
		{"Mara Quell - Ember Roads Track 14", "Ember Roads", "fragment"},
		{"Mara Quell - Ember Roads Chapter 12 [MP3]", "Ember Roads", "fragment"},
		{`[01/45] - "Mara Quell - Ember Roads.part01.rar" yEnc`, "Ember Roads", "fragment"},
		{"Ember.Roads.2019.1080p.BluRay.x264-GRP", "Ember Roads", "video"},
		{"Ember.Roads.S01E02.WEB.h264-GRP", "Ember Roads", "video"},
		// Titles that legitimately say such words.
		{"Mara Quell - The Omnibus of Salt (epub)", "The Omnibus of Salt", ""},
		{"Mara Quell - The Box Set Murders (epub)", "The Box Set Murders", ""},
		{"Mara Quell - The Complete Collection (epub)", "The Complete Collection", ""},
		{"Mara Quell - Chapter 27 (epub)", "Chapter 27", ""},
		{"Mara Quell - Disc 9 (m4b)", "Disc 9", ""},
		{"Mara Quell - Ember Roads (The Amber Trilogy) (epub)", "Ember Roads", ""},
		{"Mara Quell - Ember Roads Trilogy 02 - Iron Tide", "Iron Tide", ""},
		{"Mara Quell - Ember Roads - Book III of the Amber Trilogy", "Ember Roads", ""},
		{"Mara Quell - Ember Roads Part 2 (m4b)", "Ember Roads", ""},
		{"Mara Quell - Ember Roads (1 of 2)", "Ember Roads", ""},
		{"Mara Quell - Ember Roads (Book 1 of 4)", "Ember Roads", ""},
		{"Mara Quell - Ember Roads (Book 01)", "Ember Roads", ""},
		{"Mara Quell - Ember Roads [1-4 Stars] (epub)", "Iron Tide", ""},
		{"Mara Quell - Ember Roads Complete CD 1-8", "Ember Roads", ""},
		{"Mara Quell - Ember Roads CD1-CD8 (m4b)", "Ember Roads", ""},
		{"Mara Quell - Ember Roads 11-22 (epub)", "Ember Roads", ""},
		{"Mara Quell - Ember Roads Part 1 of 2 Complete MP3", "Ember Roads", ""},
		{"Mara Quell - Ember Roads (2018) (M4B-64) [01/16] - \"Ember Roads.nfo\"", "Ember Roads", ""},
		{"Mara Quell - Ember Roads 2014-2016 (epub)", "Ember Roads", ""},
		{"Mara Quell - The Collected Stories (epub)", "The Collected Stories", ""},
		{"Mara.Quell-Ember.Roads-AUDIOBOOK-WEB-EN-2020-GRP", "Ember Roads", ""},
	}
	for _, c := range cases {
		if got := parsebook.NotTheBook(c.name, []string{c.title}); got != c.want {
			t.Errorf("NotTheBook(%q, %q) = %q, want %q", c.name, c.title, got, c.want)
		}
	}
}

func TestNotTheBookWithAuthors(t *testing.T) {
	title := []string{"The Glass Orchard"}
	for name, want := range map[string]string{
		"The Glass Orchard Chronicles by Mara Quell":                 parsebook.NotBookPack,
		"Mara.Quell.The.Glass.Orchard.Chronicles.EPUB-GRP":           parsebook.NotBookPack,
		"Mara Quell - The Glass Orchard Chronicles, Complete":        parsebook.NotBookPack,
		"Mara Quell - The Secrets of Mara Quell's The Glass Orchard": parsebook.NotBookCompanion,
		"Mara Quell - The Secrets of Quell’s Glass Orchard":          parsebook.NotBookCompanion,
		// The series beside the book, or with its number, is an annotation.
		"The Glass Orchard Chronicles, Book 1 - The Glass Orchard by Mara Quell": "",
		"Mara Quell - The Glass Orchard Chronicles 1 - The Glass Orchard":        "",
		"Mara Quell - The Glass Orchard by Mara Quell":                           "",
		"Mara.Quell.The.Glass.Orchard.2019.EPUB-GRP":                             "",
		"Mara Quell - Quell's The Glass Orchard":                                 "",
		"Mara Quell - The Glass Orchard (The Glass Orchard Chronicles 1)":        "",
	} {
		if got := parsebook.NotTheBook(name, title, "Mara Quell"); got != want {
			t.Errorf("NotTheBook(%q) = %q, want %q", name, got, want)
		}
	}
	if got := parsebook.NotTheBook("Mara Quell - The Martian Chronicles", []string{"The Martian Chronicles"}, "Mara Quell"); got != "" {
		t.Errorf("a title with Chronicles in it: %q", got)
	}
	for name, want := range map[string]bool{
		"Mara Quell - The Glass Orchard V":             true,
		"Mara Quell - The Glass Orchard V (epub)":      true,
		"The Glass Orchard V E Quell":                  false,
		"Mara Quell - The Glass Orchard - V":           false,
		"Mara Quell - The Glass Orchard v2":            false,
		"Mara Quell - The Glass Orchard Vol 1":         false,
		"Mara Quell - The Glass Orchard V for Victory": false,
	} {
		if got := parsebook.OtherVolume(name, title, "1"); got != want {
			t.Errorf("OtherVolume(%q) = %v", name, got)
		}
	}
	if parsebook.OtherVolume("Mara Quell - The Glass Orchard V", title, "5") || parsebook.OtherVolume("Mara Quell - The Glass Orchard V", title, "") {
		t.Error("the fifth book, or one whose place is unknown, is refused")
	}
}
