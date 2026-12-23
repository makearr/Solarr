// Package language is the one table of the languages Solarr knows: their two-letter codes, the three-letter codes files
// and providers write, and their English names.
package language

import "strings"

type entry struct {
	two, three string
	// others are further spellings: the bibliographic three-letter code, and names or codes seen in the wild.
	others []string
}

// table holds every language the interface offers (web/src/lib/languages.ts) and those a provider's setting adds.
var table = []entry{
	{"en", "eng", []string{"english"}}, {"de", "deu", []string{"ger", "german"}}, {"fr", "fra", []string{"fre", "french"}},
	{"es", "spa", []string{"spanish"}}, {"it", "ita", []string{"italian"}}, {"pt", "por", []string{"portuguese"}},
	{"nl", "nld", []string{"dut", "dutch"}}, {"sv", "swe", []string{"swedish"}}, {"no", "nor", []string{"norwegian", "nb", "nob"}},
	{"da", "dan", []string{"danish"}}, {"fi", "fin", []string{"finnish"}}, {"is", "isl", []string{"ice", "icelandic"}},
	{"pl", "pol", []string{"polish"}}, {"cs", "ces", []string{"cze", "czech"}}, {"sk", "slk", []string{"slo", "slovak"}},
	{"hu", "hun", []string{"hungarian"}}, {"ro", "ron", []string{"rum", "romanian"}}, {"bg", "bul", []string{"bulgarian"}},
	{"el", "ell", []string{"gre", "greek"}}, {"tr", "tur", []string{"turkish"}}, {"ru", "rus", []string{"russian"}},
	{"uk", "ukr", []string{"ukrainian"}}, {"sr", "srp", []string{"scc", "serbian"}}, {"hr", "hrv", []string{"scr", "croatian"}},
	{"sl", "slv", []string{"slovenian"}}, {"et", "est", []string{"estonian"}}, {"lt", "lit", []string{"lithuanian"}},
	{"lv", "lav", []string{"latvian"}}, {"ja", "jpn", []string{"jp", "japanese"}}, {"ko", "kor", []string{"korean"}},
	{"zh", "zho", []string{"chi", "chinese"}}, {"hi", "hin", []string{"hindi"}}, {"ar", "ara", []string{"arabic"}},
	{"he", "heb", []string{"iw", "hebrew"}}, {"fa", "fas", []string{"per", "persian"}}, {"th", "tha", []string{"thai"}},
	{"vi", "vie", []string{"vietnamese"}}, {"id", "ind", []string{"indonesian"}}, {"ca", "cat", []string{"catalan"}},
	{"la", "lat", []string{"latin"}},
}

var twoBySpelling, threeByTwo = index()

func index() (two, three map[string]string) {
	two, three = map[string]string{}, map[string]string{}
	for _, one := range table {
		three[one.two] = one.three
		for _, spelling := range append([]string{one.two, one.three}, one.others...) {
			two[spelling] = one.two
		}
	}
	return two, three
}

// Code answers a code or English name ("eng", "English", "en-US") as the two-letter code, or "" when it is none this
// package knows.
func Code(text string) string {
	lowered := strings.ToLower(strings.TrimSpace(text))
	if code, known := twoBySpelling[lowered]; known {
		return code
	}
	primary, _, _ := strings.Cut(lowered, "-")
	return twoBySpelling[primary]
}

// Three answers the three-letter code (ISO 639-2/T) of a two-letter one; ok is false for one this package does not know.
func Three(two string) (three string, ok bool) {
	three, ok = threeByTwo[strings.ToLower(strings.TrimSpace(two))]
	return three, ok
}

// Same says two codes or names mean one language; either side empty is no match.
func Same(a, b string) bool {
	a, b = strings.ToLower(strings.TrimSpace(a)), strings.ToLower(strings.TrimSpace(b))
	if a == "" || b == "" {
		return false
	}
	return a == b || (Code(a) != "" && Code(a) == Code(b))
}
