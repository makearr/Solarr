package library

import (
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/platform/language"
)

// articles are the leading words a title of a language is filed without (calibre's per_language_title_sort_articles,
// ATTRIBUTION.md); a language without its own list is read as English.
var articles = map[string][]string{
	"en": {"the ", "a ", "an "},
	"de": {"der ", "die ", "das ", "den ", "dem ", "des ", "ein ", "eine ", "einen ", "einem ", "eines "},
	"fr": {"le ", "la ", "les ", "un ", "une ", "l'", "l’"},
	"es": {"el ", "la ", "lo ", "los ", "las ", "un ", "una ", "unos ", "unas "},
	"it": {"il ", "lo ", "la ", "i ", "gli ", "le ", "un ", "uno ", "una ", "l'", "l’", "un'", "un’"},
	"pt": {"o ", "a ", "os ", "as ", "um ", "uma ", "uns ", "umas "},
	"nl": {"de ", "het ", "een ", "'t "},
	"sv": {"en ", "ett ", "den ", "det ", "de "},
	"da": {"en ", "et ", "den ", "det ", "de "},
	"no": {"en ", "et ", "den ", "det ", "de "},
}

// SortTitle lowercases a title, collapses whitespace and drops a leading article, so "The Example Film" sorts under E.
func SortTitle(title string) string { return SortTitleIn(title, "") }

// SortTitleIn is SortTitle for a title written in a language, empty when unknown.
func SortTitleIn(title, written string) string {
	lowered := strings.Join(strings.Fields(strings.ToLower(title)), " ")
	own, known := articles[language.Code(written)]
	if !known {
		own = articles["en"]
	}
	// An English name is what most providers give a work of any language, so "The" always goes.
	for _, article := range append(slices.Clip(own), "the ") {
		if rest, ok := strings.CutPrefix(lowered, article); ok && rest != "" {
			return rest
		}
	}
	return lowered
}

var (
	honorifics   = []string{"mr", "mrs", "ms", "dr", "prof"}
	nameSuffixes = []string{"jr", "sr", "inc", "ph.d", "phd", "md", "m.d", "i", "ii", "iii", "iv", "junior", "senior"}
	// surnameParticles are filed with the surname they lead.
	surnameParticles = []string{"da", "de", "del", "della", "den", "der", "di", "du", "la", "le", "ter", "van", "von"}
	// corporate words mark a name that is no person's and is filed as written.
	corporate = []string{"agency", "corporation", "inc", "company", "team", "committee", "council", "institute", "society", "university",
		"press", "editors", "magazine", "association", "foundation", "library", "museum", "and", "&"}
)

// AuthorSort is a person's name as it is filed, "Surname, Given names" with a suffix last (calibre's
// author_to_author_sort, ATTRIBUTION.md); a name of one word, one written that way already and a body's stay.
func AuthorSort(name string) string {
	words := strings.Fields(name)
	folded := func(word string) string { return strings.TrimSuffix(strings.ToLower(word), ".") }
	if strings.Contains(name, ",") && !slices.Contains(nameSuffixes, folded(words[len(words)-1])) ||
		slices.ContainsFunc(words, func(word string) bool { return slices.Contains(corporate, folded(word)) }) {
		return name
	}
	for len(words) > 0 && slices.Contains(honorifics, folded(words[0])) {
		words = words[1:]
	}
	var suffixes []string
	for len(words) > 1 && slices.Contains(nameSuffixes, folded(strings.TrimSuffix(words[len(words)-1], ","))) {
		suffixes = append([]string{words[len(words)-1]}, suffixes...)
		words = words[:len(words)-1]
		words[len(words)-1] = strings.TrimSuffix(words[len(words)-1], ",")
	}
	if len(words) < 2 {
		return name
	}
	from := len(words) - 1
	for from > 1 && slices.Contains(surnameParticles, strings.ToLower(words[from-1])) {
		from--
	}
	sorted := strings.Join(words[from:], " ") + ", " + strings.Join(words[:from], " ")
	return strings.Join(append([]string{sorted}, suffixes...), " ")
}
