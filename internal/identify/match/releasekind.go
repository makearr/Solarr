package match

import (
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/identify/titlekey"
)

// liveGuards are the words before "live" that make it the verb or the adjective of an ordinary title.
var liveGuards = words("i we you they he she it to who will cant dont lets can long stay born how still and")

// TitleSecondaryTypes are the MusicBrainz secondary types a release's title alone suggests, for a source that names none.
// It errs towards naming one: a release wrongly left out can be added by hand, a wrongly wanted one gets downloaded.
func TitleSecondaryTypes(title string) []string {
	core, qualifiers := splitTitle(cjkVersions.Replace(title))
	outside := strings.Fields(titlekey.Fold(core, titlekey.Words))
	inside := strings.Fields(titlekey.Fold(strings.Join(qualifiers, " "), titlekey.Words))
	all := slices.Concat(outside, inside)
	whole := " " + strings.Join(all, " ") + " "
	says := func(phrases ...string) bool {
		return slices.ContainsFunc(phrases, func(phrase string) bool { return strings.Contains(whole, " "+phrase+" ") })
	}
	qualified := func(found ...string) bool {
		return slices.ContainsFunc(found, func(word string) bool { return slices.Contains(inside, word) })
	}
	last := func(found ...string) bool { return len(outside) > 0 && slices.Contains(found, outside[len(outside)-1]) }

	var types []string
	add := func(kind string, is bool) {
		if is {
			types = append(types, kind)
		}
	}
	add("Live", qualified("live", "unplugged") || says("mtv unplugged") || liveTitle(outside))
	add("Remix", says("remix", "remixes", "remixed", "rmx"))
	add("Compilation", says("greatest hits") || compilationTitle(outside) || strings.Contains(" "+strings.Join(inside, " ")+" ", " best of "))
	add("Soundtrack", says("soundtrack", "original score", "motion picture") || qualified("ost") || slices.Contains(strings.Fields(title), "OST"))
	add("Demo", qualified("demo", "demos") || says("demos") || last("demo"))
	add("Mixtape/Street", qualified("mixtape") || last("mixtape"))
	add("DJ-mix", says("dj mix", "mixed by"))
	add("Interview", qualified("interview", "interviews") || last("interviews"))
	add("Audio drama", says("audio drama"))
	add("Field recording", says("field recordings"))
	return types
}

// liveTitle finds "live at, from or in" and a trailing "live" that is not part of an ordinary phrase.
func liveTitle(outside []string) bool {
	for index, word := range outside {
		if word != "live" || index > 0 && liveGuards[outside[index-1]] {
			continue
		}
		if index == len(outside)-1 || slices.Contains([]string{"at", "from", "in"}, outside[index+1]) {
			return true
		}
	}
	return false
}

// compilationTitle is a title opening or closing on "best of".
func compilationTitle(outside []string) bool {
	joined := strings.Join(outside, " ")
	for _, opening := range []string{"best of", "the best of", "very best of", "the very best of"} {
		if joined == opening || strings.HasPrefix(joined, opening+" ") {
			return true
		}
	}
	return strings.HasSuffix(joined, " best of")
}
