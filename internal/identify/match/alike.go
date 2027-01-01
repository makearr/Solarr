package match

import (
	"slices"
	"strings"
)

const (
	// alikePenalty is how much of a title may be mistyped and still name it.
	alikePenalty = 0.2
	// shortestAlike and shortestOpening keep a short name from being read into anything.
	shortestAlike, shortestOpening = 6, 12
	openingWords                   = 3
	openingPenalty                 = 0.25
)

// NameAlike says typed words are name mistyped, or name followed by words it does not have; the lower the closer.
// A number only one side has is another work.
func NameAlike(typed, name string) (float64, bool) {
	got, want := fuzzyTokens(typed), fuzzyTokens(name)
	if len(got) == 0 || len(want) == 0 || !slices.Equal(numbersOf(got), numbersOf(want)) {
		return 0, false
	}
	letters := strings.ReplaceAll(joinFuzzy(got), " ", "")
	if len([]rune(letters)) >= shortestAlike {
		if penalty := EditPenalty(letters, strings.ReplaceAll(joinFuzzy(want), " ", "")); penalty <= alikePenalty {
			return penalty, true
		}
	}
	if len(want) < openingWords || len(want) >= len(got) || len([]rune(joinFuzzy(want))) < shortestOpening {
		return 0, false
	}
	for i, token := range want {
		if token != got[i] && (token.number || editDistance([]rune(got[i].text), []rune(token.text)) > allowedTypos(got[i], token)) {
			return 0, false
		}
	}
	return openingPenalty, true
}

func numbersOf(tokens []fuzzyToken) []string {
	var numbers []string
	for _, token := range tokens {
		if token.number {
			numbers = append(numbers, token.text)
		}
	}
	slices.Sort(numbers)
	return numbers
}
