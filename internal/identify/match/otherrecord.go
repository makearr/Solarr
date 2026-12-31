package match

import "slices"

var volumeWords = wordSet("vol volume")

// MissingWords counts the distinctive words of each title that the other lacks, a typo apart counting as held.
func MissingWords(wanted, claimed string) (lacked, added int) {
	distinctive := func(title string) []fuzzyToken {
		return slices.DeleteFunc(fuzzyTokens(title), func(token fuzzyToken) bool { return descriptorWords[token.text] || volumeWords[token.text] })
	}
	want, got := distinctive(wanted), distinctive(claimed)
	if joinFuzzy(want) == joinFuzzy(got) {
		return 0, 0
	}
	absent := func(words, from []fuzzyToken) (count int) {
		for _, word := range words {
			if !slices.ContainsFunc(from, func(other fuzzyToken) bool { return sameWord(word, other) }) {
				count++
			}
		}
		return count
	}
	return absent(want, got), absent(got, want)
}

func sameWord(a, b fuzzyToken) bool {
	if a == b {
		return true
	}
	if a.number || b.number {
		return false
	}
	return editDistance([]rune(a.text), []rune(b.text)) <= allowedTypos(a, b)
}

func allowedTypos(a, b fuzzyToken) int {
	switch length := min(len([]rune(a.text)), len([]rune(b.text))); {
	case length >= twoTypoLength:
		return 2
	case length >= oneTypoLength:
		return 1
	}
	return 0
}
