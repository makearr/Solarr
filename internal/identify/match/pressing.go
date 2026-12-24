package match

import (
	"strings"
	"unicode"
)

// PressingCore is a track title without the qualifiers that only describe its pressing: a bracketed group, or a
// trailing " - ..." segment, whose words are all noise or a year, or that is a credit. Qualifiers that tell
// recordings apart stay, so "Song (Live) (2009 Remaster)" is "Song (Live)".
func PressingCore(title string) string {
	var kept strings.Builder
	var group strings.Builder
	var open rune
	depth := 0
	for _, r := range title {
		switch {
		case depth == 0 && (r == '(' || r == '[' || r == '{'):
			depth, open = 1, r
			group.Reset()
		case depth > 0 && (r == '(' || r == '[' || r == '{'):
			depth++
			group.WriteRune(r)
		case depth > 0 && (r == ')' || r == ']' || r == '}'):
			depth--
			if depth > 0 {
				group.WriteRune(r)
				continue
			}
			if !pressingQualifier(group.String()) {
				kept.WriteRune(open)
				kept.WriteString(group.String())
				kept.WriteRune(r)
			}
		case depth > 0:
			group.WriteRune(r)
		default:
			kept.WriteRune(r)
		}
	}
	if depth > 0 { // an unclosed bracket is text, not a qualifier
		kept.WriteRune(open)
		kept.WriteString(group.String())
	}
	core := strings.Join(strings.Fields(kept.String()), " ")
	if index := strings.LastIndex(core, " - "); index > 0 && pressingQualifier(core[index+3:]) {
		core = core[:index]
	}
	return strings.TrimSpace(core)
}

// pressingQualifier reports a qualifier made only of noise words and years, or opening with a credit.
func pressingQualifier(text string) bool {
	found := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	if len(found) == 0 {
		return false
	}
	for _, word := range found {
		switch {
		case creditWords[word]:
			return true
		case noiseWords[word], word == "version", isYear(word):
		default:
			return false
		}
	}
	return true
}
