package match

import (
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Spellings of one title across writing systems.

// bridgedPenalty is how close a reading must bring two writing systems to count as compared.
const bridgedPenalty = 0.25

var simplifier = func() *strings.Replacer {
	traditional, simplified := []rune(traditionalForms), []rune(simplifiedForms)
	pairs := make([]string, 0, 2*len(traditional))
	for i, r := range traditional {
		pairs = append(pairs, string(r), string(simplified[i]))
	}
	return strings.NewReplacer(pairs...)
}()

// respell folds what one writing system spells in two ways: Traditional Chinese, and a Cyrillic "Я" set into a
// Latin name for a mirrored R.
func respell(s string) string {
	s = simplifier.Replace(s)
	if strings.ContainsAny(s, "Яя") && strings.ContainsFunc(s, isLatin) {
		s = strings.NewReplacer("Я", "r", "я", "r").Replace(s)
	}
	return s
}

// joinSpaced reads a title spaced out letter by letter ("T A T U") as one word.
func joinSpaced(normalized string) string {
	tokens := strings.Fields(normalized)
	if len(tokens) < 3 {
		return normalized
	}
	for _, token := range tokens {
		if len([]rune(token)) != 1 {
			return normalized
		}
	}
	return strings.Join(tokens, "")
}

func isLatin(r rune) bool { return unicode.Is(unicode.Latin, r) }

func isForeignLetter(r rune) bool {
	return unicode.IsLetter(r) && !isLatin(r) && !unicode.Is(unicode.Common, r)
}

// crossScript says one title is written in Latin letters alone and the other is not.
func crossScript(a, b string) bool {
	left, right := strings.ContainsFunc(norm.NFKC.String(a), isForeignLetter), strings.ContainsFunc(norm.NFKC.String(b), isForeignLetter)
	switch {
	case left == right:
		return false
	case left:
		return strings.ContainsFunc(norm.NFKC.String(b), isLatin)
	}
	return strings.ContainsFunc(norm.NFKC.String(a), isLatin)
}

// bridge is the two titles with a kana-only one written in Latin letters, when the other is Latin.
func bridge(a, b string) (string, string) {
	if !crossScript(a, b) {
		return a, b
	}
	if romaji, ok := romanise(a); ok {
		a = romaji
	}
	if romaji, ok := romanise(b); ok {
		b = romaji
	}
	return a, b
}

// Compare is EditPenalty of two titles; known is false where two writing systems meet and no reading bridges them,
// which is no evidence either way, never a mismatch.
func Compare(a, b string) (penalty float64, known bool) {
	penalty = EditPenalty(a, b)
	return penalty, penalty <= bridgedPenalty || !crossScript(a, b)
}

// Incomparable is Compare without a known answer.
func Incomparable(a, b string) bool {
	_, known := Compare(a, b)
	return !known
}

var kana = map[rune]string{
	'あ': "a", 'い': "i", 'う': "u", 'え': "e", 'お': "o", 'か': "ka", 'き': "ki", 'く': "ku", 'け': "ke", 'こ': "ko",
	'が': "ga", 'ぎ': "gi", 'ぐ': "gu", 'げ': "ge", 'ご': "go", 'さ': "sa", 'し': "shi", 'す': "su", 'せ': "se", 'そ': "so",
	'ざ': "za", 'じ': "ji", 'ず': "zu", 'ぜ': "ze", 'ぞ': "zo", 'た': "ta", 'ち': "chi", 'つ': "tsu", 'て': "te", 'と': "to",
	'だ': "da", 'ぢ': "ji", 'づ': "zu", 'で': "de", 'ど': "do", 'な': "na", 'に': "ni", 'ぬ': "nu", 'ね': "ne", 'の': "no",
	'は': "ha", 'ひ': "hi", 'ふ': "fu", 'へ': "he", 'ほ': "ho", 'ば': "ba", 'び': "bi", 'ぶ': "bu", 'べ': "be", 'ぼ': "bo",
	'ぱ': "pa", 'ぴ': "pi", 'ぷ': "pu", 'ぺ': "pe", 'ぽ': "po", 'ま': "ma", 'み': "mi", 'む': "mu", 'め': "me", 'も': "mo",
	'や': "ya", 'ゆ': "yu", 'よ': "yo", 'ら': "ra", 'り': "ri", 'る': "ru", 'れ': "re", 'ろ': "ro", 'わ': "wa", 'ゐ': "i",
	'ゑ': "e", 'を': "o", 'ん': "n", 'ゔ': "vu", 'ぁ': "a", 'ぃ': "i", 'ぅ': "u", 'ぇ': "e", 'ぉ': "o", 'ゎ': "wa",
}

// glides are the small ya, yu and yo that fuse with the syllable before them.
var glides = map[rune]string{'ゃ': "a", 'ゅ': "u", 'ょ': "o"}

// romanise writes a title whose foreign letters are all kana in Hepburn; kanji and hangul have no one reading.
func romanise(title string) (string, bool) {
	var out []string
	var found, doubled bool
	for _, r := range norm.NFKC.String(title) {
		if r >= 'ァ' && r <= 'ヶ' {
			r -= 'ァ' - 'ぁ'
		}
		syllable, known := kana[r]
		switch {
		case r == 'ー':
			continue
		case r == 'っ':
			doubled, found = true, true
			continue
		case glides[r] != "" && len(out) > 0 && strings.HasSuffix(out[len(out)-1], "i"):
			stem := strings.TrimSuffix(out[len(out)-1], "i")
			// "shi", "chi" and "ji" take the vowel alone; the rest keep the y.
			if stem != "sh" && stem != "ch" && stem != "j" {
				stem += "y"
			}
			out[len(out)-1] = stem + glides[r]
			continue
		case known:
			if doubled {
				syllable = syllable[:1] + syllable
			}
			found = true
		case isForeignLetter(r):
			return "", false
		default:
			syllable = string(r)
		}
		doubled = false
		out = append(out, syllable)
	}
	return strings.Join(out, ""), found
}
