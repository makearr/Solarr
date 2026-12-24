package match

import (
	"slices"
	"testing"
)

func TestTitleSecondaryTypes(t *testing.T) {
	for title, want := range map[string][]string{
		"Nebo (Live)":                {"Live"},
		"Nebo - Live at the Hall":    {"Live"},
		"Live in Vakor":              {"Live"},
		"Katupoken Live":             {"Live"},
		"Live":                       {"Live"},
		"Live From Tora":             {"Live"},
		"MTV Unplugged":              {"Live"},
		"Nebo (Remixes)":             {"Remix"},
		"Nebo Remixed":               {"Remix"},
		"Nebo - Vakor Remix":         {"Remix"},
		"Greatest Hits":              {"Compilation"},
		"The Best of Katupoken":      {"Compilation"},
		"Katupoken (Best Of)":        {"Compilation"},
		"Nebo (Original Soundtrack)": {"Soundtrack"},
		"Nebo OST":                   {"Soundtrack"},
		"Nebo (Demo)":                {"Demo"},
		"The Vakor Demos":            {"Demo"},
		"Nebo (Live Demos)":          {"Live", "Demo"},
		"Nebo (DJ Mix)":              {"DJ-mix"},
		"Live and Let Nebo":          nil,
		"Long Live":                  nil,
		"We Live in Vakor":           nil,
		"Born to Live":               nil,
		"Live Through Vakor":         nil,
		"Alive":                      nil,
		"Remission":                  nil,
		"Demons":                     nil,
		"The Best Day":               nil,
		"Ost":                        nil,
		"Interview with a Ghost":     nil,
		"Nebo (Deluxe Edition)":      nil,
		"Nebo (2011 Remaster)":       nil,
	} {
		if got := TitleSecondaryTypes(title); !slices.Equal(got, want) {
			t.Errorf("TitleSecondaryTypes(%q) = %v, want %v", title, got, want)
		}
	}
}
