package book

import "strings"

// isbnGroupLanguages maps an ISBN-13 registration group (the digits after 978 or 979) to the language of its area.
// A group says where a book was registered, not what it is written in, so it only backs up a title match.
var isbnGroupLanguages = map[string]string{
	"0": "en", "1": "en", "2": "fr", "3": "de", "4": "ja", "5": "ru", "7": "zh", "80": "cs", "81": "hi", "82": "no", "83": "pl",
	"84": "es", "85": "pt", "86": "sr", "87": "da", "88": "it", "89": "ko", "90": "nl", "91": "sv", "92": "",
	"94": "nl", "950": "es", "951": "fi", "952": "fi", "953": "hr", "954": "bg", "955": "si", "957": "zh", "958": "es", "959": "es",
	"960": "el", "961": "sl", "963": "hu", "964": "fa", "965": "he", "966": "uk", "967": "ms", "968": "es", "969": "ur",
	"970": "es", "971": "tl", "972": "pt", "973": "ro", "974": "th", "975": "tr", "976": "", "977": "ar", "978": "",
	"979": "id", "980": "es", "981": "en", "982": "", "983": "ms", "984": "bn", "985": "be", "986": "zh", "987": "es", "988": "zh", "989": "pt",
	"600": "fa", "601": "kk", "602": "id", "603": "ar", "604": "vi", "605": "tr", "606": "ro", "607": "es", "608": "sq",
	"609": "lt", "612": "", "613": "", "614": "", "615": "hu", "616": "th", "617": "", "618": "el", "619": "", "620": "",
}

// isbnLanguage is the language of an ISBN-13's registration group; empty when it is not one or the group names none.
func isbnLanguage(isbn string) string {
	digits := strings.NewReplacer("-", "", " ", "").Replace(isbn)
	if len(digits) != 13 || (!strings.HasPrefix(digits, "978") && !strings.HasPrefix(digits, "979")) {
		return ""
	}
	rest := digits[3:]
	for length := 1; length <= 3; length++ {
		if language, found := isbnGroupLanguages[rest[:length]]; found {
			return language
		}
	}
	return ""
}
