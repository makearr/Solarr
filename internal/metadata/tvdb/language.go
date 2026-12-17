package tvdb

import "strings"

// threeLetter is TheTVDB's spelling of each language the metadata language setting offers.
var threeLetter = map[string]string{
	"en": "eng", "ar": "ara", "bg": "bul", "ca": "cat", "cs": "ces", "da": "dan", "de": "deu", "el": "ell", "es": "spa",
	"et": "est", "fi": "fin", "fr": "fra", "he": "heb", "hi": "hin", "hr": "hrv", "hu": "hun", "id": "ind", "it": "ita",
	"ja": "jpn", "ko": "kor", "lt": "lit", "lv": "lav", "nl": "nld", "no": "nor", "pl": "pol", "pt": "por", "ro": "ron",
	"ru": "rus", "sk": "slk", "sl": "slv", "sr": "srp", "sv": "swe", "th": "tha", "tr": "tur", "uk": "ukr", "vi": "vie",
	"zh": "zho",
}

// ThreeLetter answers the three-letter code of a two-letter language.
func ThreeLetter(two string) (string, bool) {
	three, ok := threeLetter[strings.ToLower(strings.TrimSpace(two))]
	return three, ok
}

// SameLanguage says two language codes, two or three letters, name one language; either side empty is no match.
func SameLanguage(a, b string) bool {
	a, b = strings.ToLower(strings.TrimSpace(a)), strings.ToLower(strings.TrimSpace(b))
	if a == "" || b == "" {
		return false
	}
	return a == b || canonical(a) == canonical(b)
}

func canonical(code string) string {
	if len(code) != 3 {
		return code
	}
	for two, three := range threeLetter {
		if three == code {
			return two
		}
	}
	return code
}
