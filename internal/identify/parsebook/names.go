package parsebook

import (
	"strings"
	"unicode"

	"github.com/makearr/Solarr/internal/identify/releasename"
	"github.com/makearr/Solarr/internal/identify/titlekey"
)

// Names says a name is the book when its title appears as whole words with one of its authors (full name, surname or "Surname, First"), Readarr's search-criteria match; with no comparable authors the title alone decides.
func Names(name, title string, authors []string) bool {
	name = releasename.Plain(name)
	words := " " + CleanTitle(dotsToSpaces(name)) + " "
	if !containsTitle(words, title) || titlekey.OtherPart(name, title) || otherInSeries(name, title) {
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

// NamesAuthor says cleaned words (spaced at both ends) name the author: in full, or by surname of four letters or more.
func NamesAuthor(words, author string) bool {
	clean := CleanTitle(author)
	if clean == "" {
		return false
	}
	if strings.Contains(words, " "+clean+" ") {
		return true
	}
	parts := strings.Fields(clean)
	surname := parts[len(parts)-1]
	return len([]rune(surname)) >= 4 && strings.Contains(words, " "+surname+" ")
}

func containsTitle(words, title string) bool {
	for _, candidate := range titleForms(title) {
		if candidate != "" && strings.Contains(words, " "+candidate+" ") {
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

func dotsToSpaces(name string) string {
	if strings.Contains(name, " ") {
		return name
	}
	return strings.NewReplacer(".", " ", "_", " ").Replace(name)
}
