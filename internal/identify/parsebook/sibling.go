package parsebook

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/identify/releasename"
	"github.com/makearr/Solarr/internal/identify/titlekey"
)

var (
	// numberUnits follow a number that counts something other than books ("64 kbps", "2 CDs", "1 of 2").
	numberUnits  = []string{"k", "kb", "kbit", "kbps", "khz", "bit", "mb", "gb", "cd", "cds", "disc", "discs", "of", "hr", "hrs", "hours", "h", "mp3", "min"}
	// romanVolumes are the numerals read as a volume; "i", "v" and "x" are words and letters as often.
	romanVolumes = map[string]int{"ii": 2, "iii": 3, "iv": 4, "vi": 6, "vii": 7, "viii": 8, "ix": 9, "xi": 11, "xii": 12}
	volumeWordRe = regexp.MustCompile(`^(?:book|bk|vol|volume|band)$`)
	// editionExtras are what a longer title adds without being another book.
	// countingWords only number or describe a copy.
	countingWords   = []string{"book", "bk", "vol", "volume", "part", "no", "epub", "mobi", "pdf", "azw3", "ebook", "audiobook", "mp3", "m4b", "paperback", "hardcover", "print"}
	seriesBracketRe = regexp.MustCompile(`(?i)[(\[][^)\]]*\b(?:series|saga|cycle|chronicles|book|bk|vol|volume|\d{1,2})\b[^)\]]*[)\]]`)
	editionExtras   = []string{"a", "an", "anniversary", "annotated", "collectors", "complete", "deluxe", "edition", "expanded", "illustrated", "novel", "revised", "special", "the", "unabridged", "abridged"}
)

// OtherVolume says the name gives the title a number that is not the book's place in its series ("Title 3"); position is
// that place, empty when unknown.
func OtherVolume(name string, titles []string, position string) bool {
	own, err := strconv.ParseFloat(strings.TrimSpace(position), 64)
	known := err == nil
	for _, field := range fieldRe.Split(dotsToSpaces(releasename.Plain(name)), -1) {
		words := " " + titlekey.Fold(field, titlekey.Words) + " "
		for _, title := range titles {
			for _, form := range titleForms(title) {
				_, after, found := strings.Cut(words, " "+form+" ")
				if form == "" || !found {
					continue
				}
				rest := strings.Fields(after)
				if len(rest) > 1 && volumeWordRe.MatchString(rest[0]) {
					rest = rest[1:]
				}
				if len(rest) > 0 {
					if number := romanVolumes[rest[0]]; number != 0 && (!known || number != int(own)) {
						return true
					}
				}
				if len(rest) == 0 || len(rest[0]) > 2 || len(rest) > 1 && slices.Contains(numberUnits, rest[1]) {
					continue
				}
				number, err := strconv.Atoi(rest[0])
				if err != nil || number < 1 || known && number == int(own) || !known && number == 1 {
					continue
				}
				return true
			}
		}
	}
	return false
}

// NamesSibling says the name carries the longer title of another book that holds the wanted one ("Title Rising" for
// "Title"); others are the author's and the series' other titles, authors the wanted book's.
func NamesSibling(name string, titles, others, authors []string) bool {
	words := siblingWords(name, titles)
	wanted := make([]string, 0, len(titles))
	for _, title := range titles {
		wanted = append(wanted, " "+CleanTitle(title)+" ")
	}
	var authorWords []string
	for _, author := range authors {
		authorWords = append(authorWords, strings.Fields(CleanTitle(author))...)
	}
	// A provider's junk entry ("Title Author 1965", "Title Book 1") adds nothing that names another book.
	saysNothing := func(word string) bool {
		_, err := strconv.Atoi(word)
		return err == nil || slices.Contains(authorWords, word) || slices.Contains(countingWords, word)
	}
	return slices.ContainsFunc(others, func(other string) bool {
		longer := " " + CleanTitle(bracketPattern.ReplaceAllString(other, " ")) + " "
		if !strings.Contains(words, longer) {
			return false
		}
		for _, title := range wanted {
			before, after, found := strings.Cut(longer, title)
			if !found {
				continue
			}
			extra := strings.Fields(before + " " + after)
			// "Title; or, The Other Title" is the same book under its full title.
			full := strings.TrimSpace(before) == "" && strings.HasPrefix(after, "or ")
			if !full && slices.ContainsFunc(extra, func(word string) bool { return !saysNothing(word) }) &&
				!slices.ContainsFunc(extra, func(word string) bool { return slices.Contains(editionExtras, word) }) {
				return true
			}
		}
		return false
	})
}

// siblingWords are the name's words without the bracketed series it is annotated with ("Title (Title Cycle 1)"),
// where the rest still names the book.
func siblingWords(name string, titles []string) string {
	spaced := dotsToSpaces(releasename.Plain(name))
	bare := seriesBracketRe.ReplaceAllString(spaced, " ")
	words := " " + titlekey.Fold(bare, titlekey.Words) + " "
	if bare == spaced || slices.ContainsFunc(titles, func(title string) bool { return strings.Contains(words, " "+CleanTitle(title)+" ") }) {
		return words
	}
	return " " + titlekey.Fold(spaced, titlekey.Words) + " "
}
