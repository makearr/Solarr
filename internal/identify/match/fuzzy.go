package match

import (
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/makearr/Solarr/internal/identify/titlekey"
)

// The second comparison of titles, for when the classic one found nothing: it reads past how a title is written
// (split words, number spellings, filler words, umlauts, two names run together) and past single typos.

// fillerWords say nothing about which work a title names.
var fillerWords = wordSet("the a an and of movie part")

func wordSet(words string) map[string]bool {
	set := map[string]bool{}
	for _, word := range strings.Fields(words) {
		set[word] = true
	}
	return set
}

var numberWords = map[string]int{
	"one": 1, "two": 2, "three": 3, "four": 4, "five": 5, "six": 6, "seven": 7, "eight": 8, "nine": 9, "ten": 10,
	"eleven": 11, "twelve": 12, "thirteen": 13, "fourteen": 14, "fifteen": 15, "sixteen": 16, "seventeen": 17,
	"eighteen": 18, "nineteen": 19, "twenty": 20,
}

var umlautSpellings = strings.NewReplacer("ae", "a", "oe", "o", "ue", "u")

const (
	// shortestFuzzyKey keeps very short titles to the classic comparison: too much reads like them.
	shortestFuzzyKey = 5
	// oneTypoLength and twoTypoLength are the word lengths from which one or two letters may differ.
	oneTypoLength, twoTypoLength = 5, 10
)

// FuzzyHit says which name the claimed title was read as, and why it is one.
type FuzzyHit struct {
	Title   string
	Reasons []string
}

type fuzzyToken struct {
	text   string
	number bool
}

// fuzzyTokens is title as the words that tell works apart, numbers in digits.
func fuzzyTokens(title string) []fuzzyToken {
	words := strings.Fields(titlekey.Fold(respell(moveTrailingArticle(strings.TrimSpace(strings.ToLower(withoutPlainForm(title))))), titlekey.Words))
	tokens := make([]fuzzyToken, 0, len(words))
	for _, word := range words {
		word = titlekey.Synonym(word)
		if fillerWords[word] {
			continue
		}
		token := fuzzyToken{text: word}
		number := romanNumerals[word]
		if number == 0 {
			number = numberWords[word]
		}
		switch {
		case number != 0:
			token = fuzzyToken{text: strconv.Itoa(number), number: true}
		case strings.IndexFunc(word, func(r rune) bool { return !unicode.IsDigit(r) }) < 0:
			token.number = true
		default:
			token.text = umlautSpellings.Replace(word)
		}
		tokens = append(tokens, token)
	}
	if len(tokens) == 0 {
		for _, word := range words {
			tokens = append(tokens, fuzzyToken{text: word})
		}
	}
	return tokens
}

// withoutPlainForm is title without "The Series" or "The Movie"; an animated series is another work than its original.
func withoutPlainForm(title string) string {
	cut := titlekey.WithoutForm(title)
	if strings.Contains(strings.ToLower(title[len(cut):]), "animated") {
		return title
	}
	return cut
}

func joinFuzzy(tokens []fuzzyToken) string {
	var key strings.Builder
	for i, token := range tokens {
		// A space keeps two numbers two: "2 10" is not "210".
		if i > 0 && token.number && tokens[i-1].number {
			key.WriteByte(' ')
		}
		key.WriteString(token.text)
	}
	return key.String()
}

// FuzzyKey is the key two writings of one title share, "" for a title too short to be told by it. It reads past
// spacing, punctuation, filler words, number spellings and umlauts, never past a typo, so it can index a library.
func FuzzyKey(title string) string {
	key := joinFuzzy(fuzzyTokens(title))
	if len([]rune(key)) < shortestFuzzyKey {
		return ""
	}
	return key
}

// WrittenAs says claimed is one of names written differently, with no letter read past: safe without knowing the
// other works of a shelf.
func WrittenAs(claimed string, names []string) (string, bool) {
	key := FuzzyKey(claimed)
	for _, name := range names {
		if key != "" && FuzzyKey(name) == key {
			return name, true
		}
	}
	return "", false
}

// Fuzzy reads claimed as one of the wanted names; others are the names of other known works, and a claim that reads
// as one of them is not taken. A number one side has and the other lacks is another work.
func Fuzzy(claimed string, wanted, others []string) (FuzzyHit, bool) {
	got := fuzzyTokens(claimed)
	if FuzzyKey(claimed) == "" {
		return FuzzyHit{}, false
	}
	for _, other := range others {
		if FuzzyKey(other) == joinFuzzy(got) && !slices.ContainsFunc(wanted, func(w string) bool { return FuzzyKey(w) == FuzzyKey(other) }) {
			return FuzzyHit{}, false
		}
	}
	for _, name := range wanted {
		if FuzzyKey(name) == joinFuzzy(got) {
			return FuzzyHit{Title: name, Reasons: []string{"same words written differently"}}, true
		}
	}
	for _, name := range wanted {
		if typos(got, fuzzyTokens(name)) {
			return FuzzyHit{Title: name, Reasons: []string{"same words but for a typo"}}, true
		}
	}
	// A release often runs the original and a translated title together.
	for _, first := range wanted {
		head := fuzzyTokens(first)
		if len(head) == 0 || len(head) >= len(got) || FuzzyKey(first) == "" || joinFuzzy(got[:len(head)]) != joinFuzzy(head) {
			continue
		}
		rest := joinFuzzy(got[len(head):])
		for _, second := range wanted {
			if FuzzyKey(second) == rest {
				return FuzzyHit{Title: first, Reasons: []string{"two names of the work: " + first + " / " + second}}, true
			}
		}
	}
	return FuzzyHit{}, false
}

// typos says the words are the wanted ones with a letter or two wrong. It takes two words or more with one of them
// exact, so a one-word title never passes on spelling alone, and no number may differ.
func typos(got, wanted []fuzzyToken) bool {
	if len(got) != len(wanted) || len(got) < 2 {
		return false
	}
	exact, wrong := 0, 0
	for i := range got {
		switch {
		case got[i] == wanted[i]:
			exact++
		case got[i].number || wanted[i].number:
			return false
		default:
			if editDistance([]rune(got[i].text), []rune(wanted[i].text)) > allowedTypos(got[i], wanted[i]) {
				return false
			}
			wrong++
		}
	}
	return exact > 0 && wrong > 0 && wrong <= 2
}

// editDistance counts inserted, dropped, replaced and swapped letters.
func editDistance(a, b []rune) int {
	previous, row := make([]int, len(b)+1), make([]int, len(b)+1)
	var before []int
	for j := range previous {
		previous[j] = j
	}
	for i := 1; i <= len(a); i++ {
		row[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			row[j] = min(previous[j]+1, row[j-1]+1, previous[j-1]+cost)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				row[j] = min(row[j], before[j-2]+1)
			}
		}
		before, previous, row = previous, row, make([]int, len(b)+1)
	}
	return previous[len(b)]
}
