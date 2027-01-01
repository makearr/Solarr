package titlekey

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// abbreviations are words written short as often as in full.
var abbreviations = map[string]string{"volume": "vol", "pt": "part", "mister": "mr", "doctor": "dr"}

// spelledNumbers are the numbers written out, as their place in the list.
var spelledNumbers = strings.Fields("one two three four five six seven eight nine ten eleven twelve thirteen fourteen fifteen sixteen seventeen eighteen nineteen twenty")

// romanNumbers are the numerals that are no word of their own; a lone "i", "v" or "x" is one.
var romanNumbers = map[string]int{
	"ii": 2, "iii": 3, "iv": 4, "vi": 6, "vii": 7, "viii": 8, "ix": 9, "xi": 11, "xii": 12, "xiii": 13, "xiv": 14, "xv": 15,
	"xvi": 16, "xvii": 17, "xviii": 18, "xix": 19, "xx": 20,
}

var numberMarker = regexp.MustCompile(`^(?:book|bk|vol|part)$`)

// Synonym is the one form of a word written in two.
func Synonym(word string) string {
	if short, known := abbreviations[word]; known {
		return short
	}
	return word
}

// Spoken is folded words with what is said the same written the same: "book two", "pt. II" and "volume 2" number alike.
// Both sides of a comparison go through it, so it makes no two titles alike that a reader would tell apart.
func Spoken(words string) string {
	fields := strings.Fields(words)
	for i, word := range fields {
		word = Synonym(word)
		if number := romanNumbers[word]; number != 0 {
			word = strconv.Itoa(number)
		} else if i > 0 && numberMarker.MatchString(fields[i-1]) {
			if at := slices.Index(spelledNumbers, word); at >= 0 {
				word = strconv.Itoa(at + 1)
			} else if word == "i" {
				word = "1"
			} else if word == "v" {
				word = "5"
			}
		}
		fields[i] = word
	}
	return strings.Join(fields, " ")
}
