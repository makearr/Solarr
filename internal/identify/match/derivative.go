package match

import (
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
