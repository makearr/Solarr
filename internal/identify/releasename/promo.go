package releasename

import (
	"regexp"
	"slices"
	"strings"
)

// promo is the material that advertises a work under its title.
var promo = regexp.MustCompile(` (?:special look|first look|sneak peek|teaser|trailer|featurette|making of|behind the scenes) `)

var separators = strings.NewReplacer(".", " ", "_", " ", "-", " ", "(", " ", ")", " ", "[", " ", "]", " ", ":", " ")

const bonus = `(?:extras?|featurettes?|behind[ ._-]the[ ._-]scenes|deleted[ ._-]scenes|making[ ._-]of|trailers?|teasers?|special[ ._-]look|first[ ._-]look|sneak[ ._-]peek)`

var (
	// added is bonus material a release carries besides the work ("+ Featurettes", "with Trailers").
	added     = regexp.MustCompile(`(?i)(?:\+|\bwith\b|\bincl(?:uding\b|\b)\.?|\bplus\b)(?:[ ._+&-]|all\b|the\b|and\b)*` + bonus + `\b(?:(?:[ ._+&-]|and\b|all\b|the\b)+` + bonus + `\b)*`)
	anyBonus  = regexp.MustCompile(`(?i)\b` + bonus + `\b`)
	discWords = `(?:director'?s?[ ._-]?cut|final[ ._-]?cut|extended|theatrical|unrated|uncut|ultimate[ ._-]?(?:cut|edition)|(?:special|collector'?s?|anniversary|deluxe)[ ._-]?edition|criterion)`
	edition   = regexp.MustCompile(`(?i)\b` + discWords + `\b`)
	// An "Extended Trailer" is a trailer, whatever a disc of that name carries.
	ownTrailer = regexp.MustCompile(`(?i)\b(?:` + discWords + `[ ._-]+(?:trailer|teaser)|(?:trailer|teaser)[ ._-]+` + discWords + `)\b`)
)

// WithoutAdded is a release name without the bonus material it carries besides the work: what follows "+", "with" or
// "incl.", and what is named together with a disc edition.
func WithoutAdded(release string) string {
	release = added.ReplaceAllString(release, " ")
	if edition.MatchString(release) && !ownTrailer.MatchString(release) {
		release = anyBonus.ReplaceAllString(release, " ")
	}
	return release
}

// NamesPromo reports a release of promotional material: one of those words outside the work's own titles.
func NamesPromo(release string, titles ...string) bool {
	rest := spaced(WithoutAdded(release))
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
