package match

import (
	"regexp"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/identify/titlekey"
)

// derivativeActs mark another act playing an artist's songs (SoulSync's words, ATTRIBUTION.md).
var derivativeActs = []string{
	"tribute", "karaoke", "soundalike", "sound alike", "cover band", "backing track", "backing tracks", "salute to",
	"parody", "in the style of", "made famous by", "originally performed by",
}

// coverActs are read off an artist credit only: in a release name "covers" is an honest album word.
var coverActs = []string{"cover", "covers"}

// DerivativeAct says an artist credit is a tribute, cover or karaoke act that the source does not name.
func DerivativeAct(source, credit string) bool {
	return namesUnasked(source, credit, derivativeActs) || namesUnasked(source, credit, coverActs)
}

// DerivativeRelease is DerivativeAct for a release or folder name, by the narrower list.
func DerivativeRelease(source, name string) bool { return namesUnasked(source, name, derivativeActs) }

// bookDerivatives mark a book about a book, a piece of one or a thing made after it, not the book.
var bookDerivatives = []string{
	"summary of", "summary and analysis", "book summary", "study guide", "reading guide", "teacher guide", "teachers guide",
	"sparknotes", "cliffsnotes", "cliff notes", "cliffs notes", "workbook", "trivia book", "quiz book", "coloring book",
	"colouring book", "sample chapters", "free sample", "excerpt",
}

// DerivativeBook says a release or result names a summary, guide, sample or the like that the source does not.
func DerivativeBook(source, name string) bool {
	return namesUnasked(source, bonusRe.ReplaceAllString(name, " "), bookDerivatives)
}

// bonusRe is a guide that comes along with the book.
var bonusRe = regexp.MustCompile(`(?i)\b(?:with|plus|includes?|including)\s+(?:a\s+|the\s+)?(?:study|reading) guide\b`)

var rerecordings = []string{"rerecorded", "re recorded", "rerecording", "re recording"}

// StandIn says a search result is another act's take on what was asked for, or a later take of it.
func StandIn(query, title, credit string) bool {
	return DerivativeAct(query, credit) || DerivativeRelease(query, title) || namesUnasked(query, title, rerecordings)
}

func namesUnasked(source, found string, list []string) bool {
	padded := func(text string) string {
		return " " + titlekey.Fold(strings.ReplaceAll(text, "_", " "), titlekey.Words) + " "
	}
	asked, named := padded(source), padded(found)
	return slices.ContainsFunc(list, func(word string) bool {
		return strings.Contains(named, " "+word+" ") && !strings.Contains(asked, " "+word+" ")
	})
}

// aboutTitles name a book made about another one, beyond what a release name must say to be refused.
var aboutTitles = append([]string{"summary and analysis of", "analysis of", "key takeaways", "companion to", "guide to the novel"}, bookDerivatives...)

// aboutActs publish nothing but summaries and guides.
var aboutActs = []string{"sparknotes", "cliffsnotes", "supersummary", "instaread", "bookrags", "quickread", "blinkist", "getabstract"}

// aboutPartRe is a part of a title that says the whole is a summary or companion ("Title: A Companion").
var aboutPartRe = regexp.MustCompile(`(?i)^(?:summary|analysis)\s*[:\x{2013}\x{2014}]|(?:[:(\x{2013}\x{2014}]|\s-)\s*(?:an?\s+|the\s+)?(?:(?:unofficial|complete|essential)\s+)?(?:summary|analysis|companion)\b`)

// AboutBook says a search result is about a book rather than the book: a summary, study guide, analysis or companion
// the query did not ask for. It orders results, it refuses none.
func AboutBook(query, title, credit string) bool {
	if namesUnasked(query, bonusRe.ReplaceAllString(title, " "), aboutTitles) || namesUnasked(query, credit, aboutActs) {
		return true
	}
	words := func(text string) string {
		return " " + titlekey.Fold(strings.ReplaceAll(text, "_", " "), titlekey.Words) + " "
	}
	asked := words(query)
	for _, said := range []string{"summary", "analysis", "companion"} {
		if strings.Contains(asked, " "+said+" ") {
			return false
		}
	}
	// "Lantern Companion" for the query "Lantern"; "The Lady's Companion" is not one for "the lady".
	return aboutPartRe.MatchString(title) || strings.HasSuffix(words(title), asked+"companion ")
}
