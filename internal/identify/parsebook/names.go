package parsebook

import (
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/makearr/Solarr/internal/identify/releasename"
	"github.com/makearr/Solarr/internal/identify/titlekey"
)

// Names says a name is the book when its title appears as whole words with one of its authors (full name, surname or "Surname, First"), Readarr's search-criteria match; with no comparable authors the title alone decides.
func Names(name, title string, authors []string) bool {
	name = releasename.Plain(name)
	// The leading article stays: "A. F. Quell" starts with an initial, not with "a".
	words := " " + titlekey.Fold(dotsToSpaces(name), titlekey.Words) + " "
	if !containsTitle(" "+titlekey.Spoken(words)+" ", title, authors) || titlekey.OtherPart(name, title) || otherInSeries(name, title) {
		return false
	}
	anyCompared := false
	for _, author := range authors {
		if !isLatinName(author) && isLatinName(words) {
			continue
		}
		anyCompared = true
		if NamesAuthor(words, author) {
			return true
		}
	}
	return !anyCompared
}

// otherInSeries says name and title share what stands before the colon and go on differently: two books of one series
// ("Ember Roads: Flame" for "Ember Roads: Inferno"). A subtitle beginning with an article only describes the book.
func otherInSeries(name, title string) bool {
	series, own, found := strings.Cut(title, ":")
	if !found || describes(own) {
		return false
	}
	words := " " + CleanTitle(dotsToSpaces(name)) + " "
	prefix := CleanTitle(series)
	_, after, named := strings.Cut(name, ":")
	return named && !describes(after) && strings.Contains(words, " "+prefix+" ") &&
		!strings.Contains(words, " "+CleanTitle(own)+" ")
}

// describes says a subtitle is a description ("A Novel"), not a name of its own.
func describes(subtitle string) bool {
	first, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(subtitle)), " ")
	return first == "a" || first == "an"
}

// isLatinName says the text holds a Latin letter; an author without one cannot be compared with a Latin release name.
func isLatinName(text string) bool {
	return strings.IndexFunc(text, func(r rune) bool { return unicode.Is(unicode.Latin, r) }) >= 0
}

func containsTitle(words, title string, authors []string) bool {
	for _, candidate := range writings(title, authors) {
		if candidate != "" && strings.Contains(words, " "+titlekey.Spoken(candidate)+" ") {
			return true
		}
	}
	return false
}

// titleForms are the spellings of a title a name may use: whole, before its subtitle, without a leading article.
func titleForms(title string) []string {
	forms := []string{CleanTitle(title)}
	for _, cut := range []string{":", " - ", "("} {
		if before, _, found := strings.Cut(title, cut); found {
			if short := CleanTitle(before); len([]rune(short)) >= 3 {
				forms = append(forms, short)
			}
		}
	}
	return forms
}

var (
	// elided is "L'Amber", which a dotted release writes "L.Amber".
	elided = regexp.MustCompile(`(?i)\b([ld])['’](\pL)`)
	// possessive is "Somebody's Title".
	possessive = regexp.MustCompile(`^(.{3,}?)['’]s\s+(\S.*)$`)
	// germanLetters are written out where a release has no umlauts.
	germanLetters = strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "Ä", "Ae", "Ö", "Oe", "Ü", "Ue")
)

// writings are titleForms and the other ways a release writes the same title: umlauts written out, an elided article
// set off, and without the author's name where the title leads with it.
func writings(title string, authors []string) []string {
	spellings := []string{title}
	if found := possessive.FindStringSubmatch(title); found != nil &&
		slices.ContainsFunc(authors, func(author string) bool { return AuthorKey(author) == AuthorKey(found[1]) }) {
		spellings = append(spellings, found[2])
	}
	for _, spelled := range []string{germanLetters.Replace(title), elided.ReplaceAllString(title, "$1 $2")} {
		if spelled != title {
			spellings = append(spellings, spelled)
		}
	}
	var forms []string
	for _, spelled := range spellings {
		forms = append(forms, titleForms(spelled)...)
	}
	return forms
}

func dotsToSpaces(name string) string {
	if strings.Contains(name, " ") {
		return name
	}
	return strings.NewReplacer(".", " ", "_", " ").Replace(name)
}
