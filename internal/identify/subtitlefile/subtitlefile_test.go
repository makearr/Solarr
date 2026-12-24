package subtitlefile

import "testing"

func TestOf(t *testing.T) {
	for name, test := range map[string]struct {
		file string
		want Track
		ok   bool
	}{
		"plain language":        {"Invented Film (2001).en.srt", Track{Language: "en", Format: "srt"}, true},
		"three-letter language": {"Invented Film.fre.srt", Track{Language: "fr", Format: "srt"}, true},
		"regional code":         {"Invented Film.pt-BR.ass", Track{Language: "pt", Format: "ass"}, true},
		"forced":                {"Invented Film.de.forced.srt", Track{Language: "de", Forced: true, Format: "srt"}, true},
		"hearing impaired":      {"Invented Film.en.sdh.srt", Track{Language: "en", HearingImpaired: true, Format: "srt"}, true},
		"hindi":                 {"Invented Film.hi.srt", Track{Language: "hi", Format: "srt"}, true},
		"hindi, forced":         {"Invented Film.hi.forced.srt", Track{Language: "hi", Forced: true, Format: "srt"}, true},
		"english, hi mark":      {"Invented Film.en.hi.srt", Track{Language: "en", HearingImpaired: true, Format: "srt"}, true},
		"hindi, hi mark":        {"Invented Film.hi.hi.srt", Track{Language: "hi", HearingImpaired: true, Format: "srt"}, true},
		"a picture subtitle":    {"Invented Film.en.sup", Track{Language: "en", Format: "sup"}, true},
		"no language":           {"Invented Film.srt", Track{Format: "srt"}, true},
		"a language-like title": {"It.srt", Track{Format: "srt"}, true},
		"a folder in the path":  {"Season 1/Show S01E01.es.vtt", Track{Language: "es", Format: "vtt"}, true},
		"not a subtitle":        {"Invented Film.en.mkv", Track{}, false},
	} {
		t.Run(name, func(t *testing.T) {
			got, ok := Of(test.file)
			if got != test.want || ok != test.ok {
				t.Errorf("Of(%q) = %+v, %v; want %+v, %v", test.file, got, ok, test.want, test.ok)
			}
		})
	}
}
