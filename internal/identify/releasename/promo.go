package releasename

import (
	"regexp"
	"slices"
	"strings"
)

// promo is the material that advertises a work under its title.
var promo = regexp.MustCompile(` (?:special look|first look|sneak peek|teaser|trailer|featurette|making of|behind the scenes) `)

var separators = strings.NewReplacer(".", " ", "_", " ", "-", " ", "(", " ", ")", " ", "[", " ", "]", " ", ":", " ")

// NamesPromo reports a release of promotional material: one of those words outside the work's own titles.
func NamesPromo(release string, titles ...string) bool {
	rest := spaced(release)
	longest := slices.Clone(titles)
	slices.SortFunc(longest, func(a, b string) int { return len(b) - len(a) })
	for _, title := range longest {
		if words := spaced(title); words != "  " {
			rest = strings.Replace(rest, words, " ", 1)
		}
	}
	return promo.MatchString(rest)
}

func spaced(text string) string {
	return " " + strings.Join(strings.Fields(separators.Replace(strings.ToLower(text))), " ") + " "
}
