package parse

import "testing"

func TestParse_TechnicalSpellings(t *testing.T) {
	cases := []struct {
		name, album, format string
		depth, kbps         int
	}{
		{"Quillon Harbor-Amber Roads-WEBFLAC-2022-GRP", "Amber Roads", "flac", 0, 0},
		{"Quillon Harbor - Amber Roads (2013) [WEB FLAC24-44.1]", "Amber Roads", "flac", 24, 0},
		{"Quillon Harbor - Amber Roads (2013) [WEB FLAC24bit]", "Amber Roads", "flac", 24, 0},
		{"Quillon Harbor - Amber Roads (2013) [WEB FLAC24-bit]", "Amber Roads", "flac", 24, 0},
		{"Quillon_Harbor-Amber_Roads_FLAC_M4A_24_bit_Lossless", "Amber Roads", "flac", 24, 0},
		{"Quillon Harbor - Amber Roads Ogg-Vorbis Q10", "Amber Roads", "ogg", 0, 500},
		{"Quillon_Harbor-Amber_Roads-1997-OGG.Q7", "Amber Roads", "ogg", 0, 224},
		{"Quillon Harbor - Amber Roads (1966) [WavPack]", "Amber Roads", "wavpack", 0, 0},
		{"Quillon Harbor - Amber Roads(2011) (2CD) [WV]", "Amber Roads", "wavpack", 0, 0},
		{"Quillon Harbor - Amber Roads MP3 @256", "Amber Roads", "mp3", 0, 256},
		{"Quillon Harbor - Amber Roads [mp3-256-2011][tracker]", "Amber Roads", "mp3", 0, 256},
		{"Quillon Harbor - Amber Roads [2014] [Mp3-256]-V3nom [GLT]", "Amber Roads", "mp3", 0, 256},
		{"Quillon_Harbor-The_Best-(Deluxe_Edition)-2CD-2016-MTD", "The Best", "", 0, 0},
		{"Quillon Harbor-Amber Roads-NMR-2005-NMR", "Amber Roads", "", 0, 0},
		{"[TR24][OF] Quillon Harbor - Amber Roads - 2018 (Pop-Punk | Alternative Rock)", "Amber Roads", "flac", 24, 0},
		{"(Zeuhl / Progressive Rock) [WEB] Quillon Harbor - Amber Roads - 2017, FLAC (tracks), lossless", "Amber Roads", "flac", 0, 0},
		{"Quillon.Harbor.-.Amber.Roads.2005.24bit96kHz.LOSSLESS.FLAC", "Amber Roads", "flac", 24, 0},
		{"Quillon Harbor Discografia Completa MP3 @256", "Discography", "mp3", 0, 256},
	}
	for _, c := range cases {
		got := Parse(c.name)
		a := got.Attributes
		if got.Identity.Artist != "Quillon Harbor" || got.Identity.Album != c.album || a.Format != c.format || a.BitDepth != c.depth || a.BitrateKbps != c.kbps {
			t.Errorf("Parse(%q) = %q - %q format %q depth %d kbps %d, want %q format %q depth %d kbps %d",
				c.name, got.Identity.Artist, got.Identity.Album, a.Format, a.BitDepth, a.BitrateKbps, c.album, c.format, c.depth, c.kbps)
		}
	}
}

// Words that look like claims stay in a title that uses them.
func TestParse_TechnicalSpellingsLeaveTitlesAlone(t *testing.T) {
	for name, album := range map[string]string{
		"Quillon Harbor - WV Nights (2011) [FLAC]":         "WV Nights",
		"Quillon Harbor - A Bit Of Amber (2011) [FLAC]":    "A Bit Of Amber",
		"Quillon Harbor - Amber Roads 16 (2011) [FLAC]":    "Amber Roads 16",
		"Quillon Harbor - Live At Amber (12.03.1999) FLAC": "Live At Amber (12.03.1999)",
		"Quillon Harbor - (Of) Amber Roads (2011) [FLAC]":  "(Of) Amber Roads",
	} {
		if got := Parse(name).Identity.Album; got != album {
			t.Errorf("Parse(%q).Album = %q, want %q", name, got, album)
		}
	}
}
