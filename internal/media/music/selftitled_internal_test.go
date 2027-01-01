package music

import "testing"

func TestNamesAnotherRecord(t *testing.T) {
	for claimed, want := range map[string]bool{
		"Quill":                           false,
		"Quill (Deluxe Edition)":          false,
		"Quill (Self Titled)":             false,
		"S-T":                             false,
		"Quill - Quill":                   false,
		"Quill (25th Anniversary) Disc 2": false,
		"Quill SHM {US Pressing}":         false,
		"Quill Anthology":                 true,
		"Quill Greatest Hits":             true,
		"Quill Collection":                true,
		"Quill Live":                      true,
		"Quill Live in Harbour":           true,
		"Quill 2":                         true,
		"Greatest Hits":                   true,
	} {
		if got := namesAnotherRecord(claimed, "Quill", "Quill"); got != want {
			t.Errorf("namesAnotherRecord(%q) = %t", claimed, got)
		}
	}
	if namesAnotherRecord("Quill Anthology", "Quill", "Harbour Songs") {
		t.Error("an album with a title of its own is not held to it")
	}
	if namesAnotherRecord("The Quill", "Quill", "The Quill") || namesAnotherRecord("Quill Blue Album", "Quill", "Quill", "Quill (Blue Album)") {
		t.Error("the album's own names are no words left over")
	}
}

func TestRepeatedTracks(t *testing.T) {
	locals := []LocalTrack{
		{Path: "a/03 Interlude.flac", Track: 3, Duration: 60 * copyDrift},
		{Path: "a/03 Interlude (1).flac", Track: 3, Duration: 60 * copyDrift},
		{Path: "a/07 Interlude (2).flac", Track: 7, Duration: 60 * copyDrift},
		{Path: "a/Coda.flac", Duration: 60 * copyDrift},
		{Path: "a/Coda (2).flac", Duration: 90 * copyDrift},
	}
	copies := repeatedTracks(locals)
	if len(copies) != 1 || copies[1] != 0 {
		t.Errorf("copies = %v, want the second file on the first", copies)
	}
}
