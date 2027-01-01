package match

import (
	"regexp"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/identify/titlekey"
)

// seasonName is what a release calls a season beside the work's names.
var seasonName = regexp.MustCompile(`^(?:(?:the )?final season|season \d+)$`)

// NamesOneWork says claimed is two or more of the work's names side by side ("Name Other Name", "Name AKA Other",
// "Name (Original)"), or a name and what its season is called: full agreement, no extra words.
func NamesOneWork(claimed string, names []string) bool {
	known := make(map[string]bool, len(names))
	for _, name := range names {
		if words := titlekey.Fold(name, titlekey.Words); words != "" {
			known[words] = true
		}
	}
	var words []string
	for _, word := range strings.Fields(titlekey.Fold(claimed, titlekey.Words)) {
		if word != "aka" {
			words = append(words, word)
		}
	}
	return len(known) > 0 && madeOf(words, known, nil, 0)
}

// madeOf says words split into known names, none twice, and season names; used holds the names already read.
func madeOf(words []string, known map[string]bool, used []string, seasons int) bool {
	if len(words) == 0 {
		return len(used) > 0 && len(used)+seasons > 1
	}
	for end := len(words); end > 0; end-- {
		piece := strings.Join(words[:end], " ")
		switch {
		case known[piece] && !slices.Contains(used, piece):
			if madeOf(words[end:], known, append(used, piece), seasons) {
				return true
			}
		case seasonName.MatchString(piece):
			if madeOf(words[end:], known, used, seasons+1) {
				return true
			}
		}
	}
	return false
}
