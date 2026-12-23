package language

import "testing"

func TestCode(t *testing.T) {
	for text, want := range map[string]string{
		"en": "en", "eng": "en", "English": "en", "en-US": "en", "pt-BR": "pt", "GER": "de", "deu": "de",
		"ukr": "uk", "heb": "he", "ara": "ar", "rum": "ro", "tr": "tr", "und": "", "": "", "sdh": "", "fil": "",
	} {
		if got := Code(text); got != want {
			t.Errorf("Code(%q) = %q, want %q", text, got, want)
		}
	}
}

// A spelling listed twice would silently belong to the later language.
func TestTable_NoSpellingNamesTwoLanguages(t *testing.T) {
	seen := map[string]string{}
	for _, one := range table {
		for _, spelling := range append([]string{one.two, one.three}, one.others...) {
			if other, taken := seen[spelling]; taken {
				t.Errorf("%q is listed for %s and %s", spelling, other, one.two)
			}
			seen[spelling] = one.two
		}
	}
}

func TestThreeAndSame(t *testing.T) {
	if three, ok := Three("DE"); three != "deu" || !ok {
		t.Errorf("Three(DE) = %q, %v", three, ok)
	}
	if _, ok := Three("xx"); ok {
		t.Error("Three knows xx")
	}
	for _, test := range []struct {
		a, b string
		want bool
	}{{"ger", "de", true}, {"eng", "en-GB", true}, {"xx", "xx", true}, {"xx", "yy", false}, {"", "", false}, {"en", "de", false}} {
		if got := Same(test.a, test.b); got != test.want {
			t.Errorf("Same(%q, %q) = %v, want %v", test.a, test.b, got, test.want)
		}
	}
}
