package releasename

import (
	"regexp"
	"strings"
	"unicode"
)

var (
	// hashedRuns are the unbroken runs an obfuscated post is named after; a run with no digit is taken for words.
	hashedRuns = regexp.MustCompile(`^(?:[0-9a-zA-Z]{24}|[A-Z]{11}\d{3}$|[a-z]{12}\d{3}$)`)
	// hashedNames are other shapes no title has.
	hashedNames = regexp.MustCompile(`^(?:Backup_\d{5,}S\d{2}-\d{2}|123|\d{6}_\d{2}|(?i:abc|b00bs))$|^(?i:abc)[-_. ](?i:xyz)`)
)

// Hashed reports a name, without its file extension, that says nothing: an obfuscated post or a placeholder.
func Hashed(name string) bool {
	if lower := strings.ToLower(name); strings.Contains(lower, "password") && strings.Contains(lower, "yenc") {
		return true
	}
	if hashedNames.MatchString(name) {
		return true
	}
	run := hashedRuns.FindString(name)
	return run != "" && strings.ContainsFunc(run, unicode.IsDigit)
}
