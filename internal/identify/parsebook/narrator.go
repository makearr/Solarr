package parsebook

import (
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/makearr/Solarr/internal/identify/releasename"
	"github.com/makearr/Solarr/internal/identify/titlekey"
)

var (
	// saidRe is a name that says who reads it; braces are Audiobookshelf's.
	saidRe = regexp.MustCompile(`(?i)\b(?:read by|narrated by|narrator:?|gelesen von|gesprochen von|sprecher:?|lu par|le[ií]do por)\s+([^\[\](){},;/|]+?)\s*(?:$|[\[\](){},;/|]|\s-\s)|\{([^{}]+)\}`)
	// notNarrator are words a reader is said with that name nobody.
	notNarrator = []string{"the author", "author", "unabridged", "abridged", "dem autor"} //nolint:misspell // German
)

// Narrator is who the name says reads it ("read by X", "{X}"), empty when it says nobody.
func Narrator(name string) string {
	found := saidRe.FindStringSubmatch(dotsToSpaces(releasename.Plain(name)))
	if found == nil {
		return ""
	}
	narrator := strings.TrimSpace(found[1] + found[2])
	if words := len(strings.Fields(narrator)); words < 2 || words > 4 || !strings.ContainsFunc(narrator, unicode.IsLetter) || slices.Contains(notNarrator, strings.ToLower(narrator)) {
		return ""
	}
	return narrator
}

// NamesNarrator says the name names one of the narrators in full. One who is also an author, or whose name the title
// holds, counts only where the name says they read it: every release of the book names them.
func NamesNarrator(name string, narrators, others []string) (string, bool) {
	fold := func(text string) string {
		return " " + strings.Join(strings.Fields(titlekey.Fold(strings.NewReplacer(".", " ", "_", " ").Replace(text), titlekey.Words)), " ") + " "
	}
	words, said := fold(releasename.Plain(name)), fold(Narrator(name))
	for _, narrator := range narrators {
		wanted := fold(narrator)
		if strings.TrimSpace(wanted) == "" {
			continue
		}
		if said == wanted {
			return narrator, true
		}
		elsewhere := slices.ContainsFunc(others, func(other string) bool { return strings.Contains(fold(other), wanted) })
		if !elsewhere && strings.Contains(words, wanted) && len(strings.Fields(wanted)) > 1 {
			return narrator, true
		}
	}
	return "", false
}
