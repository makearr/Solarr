package match

import "testing"

func TestPressingCore(t *testing.T) {
	for title, want := range map[string]string{
		"Song":                          "Song",
		"Song (2011 Remaster)":          "Song",
		"Song (Remastered Version)":     "Song",
		"Song - 2011 Remaster":          "Song",
		"Song (feat. Other Name)":       "Song",
		"Song [Explicit]":               "Song",
		"Song (Live)":                   "Song (Live)",
		"Song (Live) (2009 Remaster)":   "Song (Live)",
		"Song - Part 2":                 "Song - Part 2",
		"A - B":                         "A - B",
		"Song (Shep's club mix)":        "Song (Shep's club mix)",
		"Song (Mono) (Album Version)":   "Song",
		"Song (Acoustic Demo":           "Song (Acoustic Demo",
		"(2011 Remaster)":               "",
		"Song (Bonus Track) - Remaster": "Song",
	} {
		if got := PressingCore(title); got != want {
			t.Errorf("PressingCore(%q) = %q, want %q", title, got, want)
		}
	}
}
