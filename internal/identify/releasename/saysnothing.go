package releasename

import (
	"regexp"
	"strings"
	"unicode"
)

// ripStems are the names disc rippers and cameras give a file.
var ripStems = regexp.MustCompile(`(?i)^(title_?t?\d+|vts_\d+_\d+|\d{1,6})$`)

// SaysNothing reports a file or folder name, without its extension, that names no work: it only sorts files, was made
// up by a poster, or is one unbroken run of letters and digits.
func SaysNothing(name string) bool {
	if FolderSaysNothing(name) || Hashed(name) || ripStems.MatchString(name) {
		return true
	}
	return len(name) >= 12 && !strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) &&
		strings.ContainsFunc(name, unicode.IsDigit) && strings.ContainsFunc(name, unicode.IsLetter)
}
