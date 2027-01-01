package book

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/language"
)

// undatedYear is the last year a source writes for "unknown" (0, 1 and calibre's 101).
const undatedYear = 101

var (
	// boilerplateRe marks a reprinter's text about the copy rather than the book.
	boilerplateRe = regexp.MustCompile(`(?i)reproduction of (?:the|an) original|this is an? (?:exact )?reproduction|scarce antiquarian|selected by scholars|` +
		`been deemed|facsimile reprint|may (?:contain|have) (?:some )?imperfections|print[- ]on[- ]demand|public domain in the|scanned (?:copy|pages)|ocr errors`)
	// paddingRe is what lengthens a description and says nothing: addresses and Open Library's "also contained in" tail.
	paddingRe = regexp.MustCompile(`(?s)https?://\S+|\n-{4,}.*$`)
)

// fuller takes what is better in any answer than in the preferred one: the earliest credible year of first publication
// and the longest description in the book's language. A file of the library's own answers before any of them.
func fuller(book Book, answers []Book) Book {
	local := func(answer Book) bool {
		return len(answer.Sources) > 0 && strings.HasPrefix(answer.Sources[0], settings.LocalSourcePrefix)
	}
	if book.Year <= undatedYear {
		book.Year = 0
	}
	ownYear, ownText := 0, ""
	for _, answer := range answers {
		if local(answer) && ownYear == 0 && answer.Year > undatedYear {
			ownYear = answer.Year
		}
		if local(answer) && ownText == "" {
			ownText = answer.Overview
		}
		if answer.Year > undatedYear && (book.Year == 0 || answer.Year < book.Year) {
			book.Year = answer.Year
		}
		other := answer.Language != "" && book.Language != "" && !language.Same(answer.Language, book.Language)
		if !other && betterText(answer.Overview, book.Overview) {
			book.Overview = answer.Overview
		}
	}
	if ownYear > 0 {
		book.Year = ownYear
	}
	if ownText != "" {
		book.Overview = ownText
	}
	return book
}

// betterText says a description tells more than the one held: in the same script, not a reprinter's, and longer.
func betterText(candidate, held string) bool {
	text := func(s string) string { return strings.TrimSpace(paddingRe.ReplaceAllString(cleanText(s), "")) }
	candidate, held = text(candidate), text(held)
	switch {
	case candidate == "":
		return false
	case held == "":
		return true
	case script(candidate) != script(held), boilerplateRe.MatchString(candidate) && !boilerplateRe.MatchString(held):
		return false
	case boilerplateRe.MatchString(held) && !boilerplateRe.MatchString(candidate):
		return true
	}
	return utf8.RuneCountInString(candidate) > utf8.RuneCountInString(held)
}

// script is the alphabet most of a text's letters are written in.
func script(text string) int {
	tables := []*unicode.RangeTable{unicode.Latin, unicode.Cyrillic, unicode.Greek, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul, unicode.Arabic, unicode.Hebrew, unicode.Thai}
	counts := make([]int, len(tables))
	for _, r := range text {
		if at := slices.IndexFunc(tables, func(table *unicode.RangeTable) bool { return unicode.Is(table, r) }); at >= 0 {
			counts[at]++
		}
	}
	return slices.Index(counts, slices.Max(counts))
}
