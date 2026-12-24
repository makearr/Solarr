package match

import (
	"testing"
	"time"
)

// One row per rule: may the second title be the first one's recording.
func TestAnotherRecording(t *testing.T) {
	for _, test := range []struct {
		a, b  string
		vouch Vouch
		want  bool
	}{
		{"Vakor Mel (Club Mix)", "Vakor Mel (Radio Mix)", VouchLength, true},
		{"Vakor Mel (Live at Nebo)", "Vakor Mel (Live at Tora)", VouchAudio, true},
		{"Vakor Mel (Live at Nebo)", "Vakor Mel (Live at Nebo)", VouchNone, false},
		{"Vakor Mel (Live at the Nebo)", "Vakor Mel - Live At Nebo", VouchNone, false},
		{"Vakor Mel (Live)", "Vakor Mel (Live at Nebo)", VouchNone, true},
		{"Vakor Mel (Live)", "Vakor Mel (Live at Nebo)", VouchAudio, false},
		{"Vakor Mel (Live)", "Vakor Mel", VouchNone, true},
		{"Vakor Mel (Live)", "Vakor Mel", VouchAudio, false},
		{"Vakor Mel", "Vakor Mel (Live at Nebo)", VouchAudio, false},
		{"Vakor Mel (Instrumental)", "Vakor Mel", VouchLength, true},
		{"Vakor Mel", "Vakor Mel (Karaoke)", VouchLength, true},
		{"Vakor Mel", "Vakor Mel (Radio Edit)", VouchNone, true},
		{"Vakor Mel", "Vakor Mel (Radio Edit)", VouchAudio, true},
		{"Vakor Mel", "Vakor Mel (Radio Edit)", VouchLength, false},
		{"Vakor Mel", "Vakor Mel (Single Edit)", VouchNone, true},
		{"Vakor Mel", "Vakor Mel (Extended)", VouchNone, true},
		{"Vakor Mel", "Vakor Mel (Slowed + Reverb)", VouchLength, true},
		{"Vakor Mel", "Vakor Mel (Sped Up)", VouchLength, true},
		{"Vakor Mel", "Vakor Mel (Re-Recorded)", VouchLength, true},
		{"Vakor Mel", "Vakor Mel (Rilo's Version)", VouchLength, true},
		{"Vakor Mel", "Vakor Mel (Nebo Version)", VouchNone, true},
		{"Vakor Mel", "Vakor Mel (Nebo Version)", VouchLength, false},
		{"Vakor Mel", "Vakor Mel (Album Version)", VouchNone, false},
		{"Vakor Mel", "Vakor Mel (Single Version)", VouchNone, false},
		{"Vakor Mel", "Vakor Mel (Original Mix)", VouchNone, true},
		{"Vakor Mel", "Vakor Mel - 2011 Remaster", VouchNone, false},
		{"Vakor Mel", "Vakor Mel (Remastered 2011)", VouchNone, false},
		{"Vakor Mel", "Vakor Mel - Live; 1994 Remaster", VouchNone, true},
		{"Vakor Mel (Live)", "Vakor Mel - Live; 1994 Remaster", VouchNone, false},
		{"Vakor Mel", "Vakor Mel (feat. Rilo Dan)", VouchNone, false},
		{"Vakor Mel", "Vakor Mel (You Know Me Like That)", VouchNone, false},
		{"Vakor Mel", "Olive Vakor Mel (Olive)", VouchNone, false},
		{"Vakor Mel", "Vakor Mel (Mixtape)", VouchNone, false},
		{"Vakor Mel", "Vakor Mel (Take 3)", VouchNone, true},
		{"Vakor Mel", "Vakor Mel (Take Me Home)", VouchNone, false},
		{"Vakor Mel", "Vakor Mel - Live", VouchNone, true},
		{"Vakor Mel", "Vakor Mel ~Acoustic~", VouchNone, true},
		{"Vakor Mel", "Vakor Mel 〜Live〜", VouchNone, true},
		{"Vakor Mel", "Vakor Mel－Instrumental", VouchNone, true},
		{"Vakor Mel", "Vakor Mel (ライブ)", VouchNone, true},
		{"Vakor Mel (ライブ)", "Vakor Mel (Live)", VouchNone, false},
		{"Vakor Mel", "Vakor Mel【Instrumental】", VouchNone, true},
		{"Vakor Vol. 2", "Vakor Vol. 3", VouchLength, true},
		{"Vakor Part 638", "Vakor Part 160", VouchLength, true},
		{"Vakor 2", "Vakor 2 (2011 Remaster)", VouchNone, false},
		{"Vakor", "Vakor 2", VouchNone, false},
	} {
		if got := AnotherRecording(test.a, test.b, test.vouch); got != test.want {
			t.Errorf("AnotherRecording(%q, %q, %d) = %t, want %t", test.a, test.b, test.vouch, got, test.want)
		}
	}
}

func TestLacksVersion(t *testing.T) {
	for _, test := range []struct {
		wanted, found string
		want          bool
	}{
		{"Vakor Mel (Instrumental)", "Vakor Mel", true},
		{"Vakor Mel", "Vakor Mel (Instrumental)", false},
		{"Vakor Mel (Remix)", "Vakor Mel (Demo)", true},
		{"Vakor Vol. 2", "Vakor Vol. 3", true},
	} {
		if got := LacksVersion(test.wanted, test.found, VouchAudio); got != test.want {
			t.Errorf("LacksVersion(%q, %q) = %t, want %t", test.wanted, test.found, got, test.want)
		}
	}
}

func TestSongCoreAndPenalty(t *testing.T) {
	for title, want := range map[string]string{
		"Vakor Mel":                         "Vakor Mel",
		"Vakor Mel (Live) [2011 Remaster]":  "Vakor Mel",
		"Vakor Mel - Live at Nebo":          "Vakor Mel",
		"Vakor Mel - Live - 2011 Remaster":  "Vakor Mel",
		"Vakor Mel - Remastered 2011":       "Vakor Mel",
		"Vakor Mel - Slowed + Reverb":       "Vakor Mel",
		"Vakor - Radio Ga Ga":               "Vakor - Radio Ga Ga",
		"Vakor - Piano Man":                 "Vakor - Piano Man",
		"Vakor - Live Forever":              "Vakor - Live Forever",
		"Vakor - Pt. 2":                     "Vakor - Pt. 2",
		"Vakor - Interlude":                 "Vakor - Interlude",
		"Ålbüm Ñame (Deluxe)":               "Ålbüm Ñame",
		"(Intro)":                           "",
		"Vakor Mel 〜Live〜":                  "Vakor Mel",
		"A Mobanif (You Know Me Like That)": "A Mobanif",
	} {
		if got := SongCore(title); got != want {
			t.Errorf("SongCore(%q) = %q, want %q", title, got, want)
		}
	}
	for _, pair := range [][2]string{
		{"Ålbüm Ñame", "Album Name"},
		{"Vakor Mel", "Vakor Mel - Live"},
		{"Vakor Mel (Live)", "Vakor Mel"},
	} {
		if got := SongPenalty(pair[0], pair[1]); got != 0 {
			t.Errorf("SongPenalty(%q, %q) = %v, want 0", pair[0], pair[1], got)
		}
	}
}

func TestAnotherLength(t *testing.T) {
	for _, test := range []struct {
		wanted, found int
		want          bool
	}{
		{200, 169, true}, {200, 170, false}, {60, 50, false}, {60, 49, true},
		{200, 251, true}, {200, 250, false}, {60, 90, false}, {60, 91, true}, {0, 500, false}, {200, 0, false},
	} {
		if got := AnotherLength(time.Duration(test.wanted)*time.Second, time.Duration(test.found)*time.Second); got != test.want {
			t.Errorf("AnotherLength(%d, %d) = %t, want %t", test.wanted, test.found, got, test.want)
		}
	}
}

func TestDerivativeActs(t *testing.T) {
	for _, test := range []struct {
		source, credit  string
		act, asARelease bool
	}{
		{"Vakor", "Vakor Tribute Band", true, true},
		{"Vakor", "The Karaoke Crew", true, true},
		{"Vakor", "Made Famous By Vakor", true, true},
		{"Vakor", "Vakor Covers", true, false},
		{"Vakor", "Vakor Orchestra", false, false},
		{"Vakor Tribute", "Vakor Tribute", false, false},
		{"Vakor", "Vakor Tributaries", false, false},
		{"Vakor", "Vakor_-_A_Salute_To_Vakor", true, true},
	} {
		if got := DerivativeAct(test.source, test.credit); got != test.act {
			t.Errorf("DerivativeAct(%q, %q) = %t, want %t", test.source, test.credit, got, test.act)
		}
		if got := DerivativeRelease(test.source, test.credit); got != test.asARelease {
			t.Errorf("DerivativeRelease(%q, %q) = %t, want %t", test.source, test.credit, got, test.asARelease)
		}
	}
}
