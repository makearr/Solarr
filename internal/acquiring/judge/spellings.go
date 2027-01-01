package judge

import (
	"maps"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/makearr/Solarr/internal/identify/titlekey"
)

// withPlainSpellings adds to a tier the ASCII form of each text query whose Latin letters carry marks: release names mostly drop them.
func withPlainSpellings(tiers [][]Query) [][]Query {
	widened := make([][]Query, len(tiers))
	for i, tier := range tiers {
		widened[i] = tier
		for _, query := range tier {
			plain := plainLatin(query.Text)
			if plain == query.Text || slices.ContainsFunc(widened[i], func(asked Query) bool { return asks(asked, query, plain) }) {
				continue
			}
			extra := query
			extra.Text = plain
			widened[i] = append(slices.Clip(widened[i]), extra)
		}
	}
	return widened
}

// asks says asked already puts the plain text to the indexer, give or take punctuation.
func asks(asked, like Query, plain string) bool {
	return asked.Function == like.Function && maps.Equal(asked.Extra, like.Extra) &&
		asked.Text == plainLatin(asked.Text) && titlekey.Fold(asked.Text, titlekey.Words) == titlekey.Fold(plain, titlekey.Words)
}

// plainLatin drops the marks of Latin letters only: other scripts' marks change which letter it is.
func plainLatin(text string) string {
	var plain strings.Builder
	for _, r := range norm.NFC.String(text) {
		if r >= utf8.RuneSelf && unicode.Is(unicode.Latin, r) {
			plain.WriteString(titlekey.FoldAccents(string(r)))
			continue
		}
		plain.WriteRune(r)
	}
	return plain.String()
}
