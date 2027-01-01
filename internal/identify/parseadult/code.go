package parseadult

import (
	"regexp"
	"strings"
	"unicode"
)

var (
	// A site's scene code stands first, bare or in a tag ("[ABC-123]", "ABC_123 ..."), is the whole name ("abc123"), or is an FC2 number anywhere.
	leadingCode = regexp.MustCompile(`^\s*\[?\s*([A-Za-z]{2,6}[-_]\d{3,5})[A-Za-z]?(?:$|[\s._\]\[()-])`)
	wholeCode   = regexp.MustCompile(`^\s*([A-Za-z]{2,6}\d{3,5})[A-Za-z]?\s*$`)
	numberCode  = regexp.MustCompile(`(?i)\b(FC2[-_ ]?PPV[-_ ]?\d{4,8})\b`)
)

// Code is the scene code a name carries, as CodeKey writes it; "" when it carries none.
func Code(name string) string {
	name = fileEnding.ReplaceAllString(name, "")
	for _, re := range []*regexp.Regexp{numberCode, leadingCode, wholeCode} {
		if match := re.FindStringSubmatch(name); match != nil {
			return CodeKey(match[1])
		}
	}
	return ""
}

// CodeKey is a scene code as two spellings of it share it: letters and digits only, and no part letter.
func CodeKey(code string) string {
	key := strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToUpper(r)
		}
		return -1
	}, code)
	if n := len(key); n > 1 && !unicode.IsDigit(rune(key[n-1])) && unicode.IsDigit(rune(key[n-2])) {
		return key[:n-1]
	}
	return key
}
