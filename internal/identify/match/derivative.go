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
