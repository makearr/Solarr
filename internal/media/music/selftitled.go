package music

import (
	"regexp"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/identify/titlekey"
)

// releaseVocabulary is what a release name says about a pressing rather than about which record it is.
var releaseVocabulary = regexp.MustCompile(`^(?:self|titled|selftitled|s|t|st|the|and|with|album|deluxe|expanded|edition|ed|version|remaster|remastered|reissue|` +
	`anniversary|bonus|track|tracks|limited|special|collectors?|press|pressing|japan|japanese|us|usa|uk|eu|shm|sacd|hdcd|mfsl|mono|stereo|` +
	`cd|cds|\dcds?|disc|discs|lp|vinyl|web|flac|mp3|digipak|promo|explicit|clean|kbps|khz|bit|16bit|24bit|320|` +
	`(?:19|20)\d\d|\d{1,3}(?:st|nd|rd|th))$`)

// discNumber is "disc 2" or "cd 1", whose number would else read as a sequel's.
var discNumber = regexp.MustCompile(`\b(?:cd|disc) \d\b`)

var bracketed = regexp.MustCompile(`\([^()]*\)|\[[^][]*\]`)

// namesAnotherRecord says an album titled as its artist is claimed by a name with words left over: "Quill Anthology"
// or "Quill Live" is not the album "Quill".
func namesAnotherRecord(claimed, artist string, titles ...string) bool {
	act := bareWords(artist)
	if len(act) == 0 || len(titles) == 0 || !slices.Equal(bareWords(bracketed.ReplaceAllString(titles[0], "")), act) {
		return false
	}
	left := words(claimed)
	// The album's own names first, the longest of them, then the act's.
	names := [][]string{act}
	for _, title := range titles {
		names = append(names, bareWords(title))
	}
	slices.SortStableFunc(names, func(a, b []string) int { return len(b) - len(a) })
	for _, name := range names {
		left = without(left, name)
	}
	return slices.ContainsFunc(strings.Fields(discNumber.ReplaceAllString(strings.Join(left, " "), "")), func(word string) bool {
		return !releaseVocabulary.MatchString(word)
	})
}

func words(text string) []string { return strings.Fields(titlekey.Fold(text, titlekey.Words)) }

// bareWords are a name's words without a leading article.
func bareWords(name string) []string {
	found := words(name)
	if len(found) > 1 && found[0] == "the" {
		return found[1:]
	}
	return found
}

// without removes every run of name from list.
func without(list, name []string) []string {
	if len(name) == 0 {
		return list
	}
	var out []string
	for i := 0; i < len(list); i++ {
		if i+len(name) <= len(list) && slices.Equal(list[i:i+len(name)], name) {
			i += len(name) - 1
			continue
		}
		out = append(out, list[i])
	}
	return out
}
