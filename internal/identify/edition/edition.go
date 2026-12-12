// Package edition chooses between the language editions of one title: the language the file itself shows first, then the
// languages the library prefers. Every media type with language editions (comics, books, audiobooks) asks it.
package edition

import (
	"regexp"
	"slices"
	"strings"
)

var names = map[string]string{
	"en": "en", "eng": "en", "english": "en", "fr": "fr", "fre": "fr", "fra": "fr", "french": "fr", "de": "de", "ger": "de", "deu": "de", "german": "de",
	"es": "es", "spa": "es", "spanish": "es", "it": "it", "ita": "it", "italian": "it", "pt": "pt", "por": "pt", "portuguese": "pt",
	"ja": "ja", "jpn": "ja", "jp": "ja", "japanese": "ja", "ko": "ko", "kor": "ko", "korean": "ko", "zh": "zh", "chi": "zh", "zho": "zh", "chinese": "zh",
	"ru": "ru", "rus": "ru", "russian": "ru", "nl": "nl", "dut": "nl", "nld": "nl", "dutch": "nl", "sv": "sv", "swe": "sv", "swedish": "sv",
	"pl": "pl", "pol": "pl", "polish": "pl", "da": "da", "dan": "da", "danish": "da", "no": "no", "nor": "no", "norwegian": "no", "fi": "fi", "fin": "fi", "finnish": "fi",
}

// Code is a language as ISO 639-1 ("en-US", "eng" and "English" are "en"); empty when it is not one this knows.
func Code(language string) string {
	lowered := strings.ToLower(strings.TrimSpace(language))
	if code, known := names[lowered]; known {
		return code
	}
	if primary, _, found := strings.Cut(lowered, "-"); found {
		return names[primary]
	}
	return ""
}

// taggedLanguage is a language written as a bracketed or dotted tag in a name: "[German]", "(fr)", ".ger.".
var taggedLanguage = regexp.MustCompile(`(?i)[\[(._ -](english|french|german|spanish|italian|portuguese|japanese|korean|chinese|russian|dutch|swedish|polish|danish|norwegian|finnish|eng|fre|fra|ger|deu|spa|ita|por|jpn|kor|rus|nl|fr|de|es|it|pt|ja|ko|ru)[\])._ -]`)

// FromName reads the language a file or folder name claims; empty when it claims none. A bare two-letter word counts only
// inside brackets, so "It" in a title is not Italian.
func FromName(name string) string {
	padded := " " + name + " "
	for _, match := range taggedLanguage.FindAllStringSubmatchIndex(padded, -1) {
		word := padded[match[2]:match[3]]
		opener, closer := padded[match[0]], padded[match[1]-1]
		bracketed := opener == '[' && closer == ']' || opener == '(' && closer == ')'
		if len(word) <= 3 && !bracketed {
			continue
		}
		if code := Code(word); code != "" {
			return code
		}
	}
	return ""
}

// Narrow keeps the editions of one title that are in the wanted language: the file's own, else the first of the
// preferred languages any edition is in. It never narrows to nothing, and editions of unknown language never match.
func Narrow[T any](editions []T, languageOf func(T) string, file string, preferred []string) []T {
	if len(editions) < 2 {
		return editions
	}
	for _, wanted := range append([]string{file}, preferred...) {
		if wanted == "" {
			continue
		}
		var matching []T
		for _, one := range editions {
			if Code(languageOf(one)) == wanted {
				matching = append(matching, one)
			}
		}
		if len(matching) > 0 {
			return matching
		}
	}
	return editions
}

// BeyondClaim widens past a claim that fits only unwanted editions: when every edition that fits it (a folder's year, a
// series' start) is in a language neither the file nor the library wants, the one edition of the title in a wanted
// language at any claim is the answer. false when some claimed edition is wanted, or none or several wanted ones exist.
func BeyondClaim[T any](claimed, all []T, languageOf func(T) string, titleOf func(T) string, written, file string, preferred []string) (T, bool) {
	var none T
	if len(claimed) == 0 {
		return none, false
	}
	for _, one := range claimed {
		if !Foreign(languageOf(one), file, preferred) {
			return none, false
		}
	}
	var wanted []T
	for _, one := range all {
		if Code(languageOf(one)) != "" && !Foreign(languageOf(one), file, preferred) {
			wanted = append(wanted, one)
		}
	}
	wanted = ExactSpelling(wanted, titleOf, written)
	if len(wanted) != 1 {
		return none, false
	}
	return wanted[0], true
}

// ExactSpelling keeps the editions titled as written, case aside but accents kept, when some but not all are: the
// folded match that joins an accented title to its plain spelling must not decide between them.
func ExactSpelling[T any](editions []T, titleOf func(T) string, written string) []T {
	if len(editions) < 2 || strings.TrimSpace(written) == "" {
		return editions
	}
	var exact []T
	for _, one := range editions {
		if strings.EqualFold(strings.TrimSpace(titleOf(one)), strings.TrimSpace(written)) {
			exact = append(exact, one)
		}
	}
	if len(exact) == 0 {
		return editions
	}
	return exact
}

// Foreign says an edition is in a language known to be neither the file's own nor, when the file states none, one the
// library prefers. An edition of unknown language, or no stated preference, is never foreign.
func Foreign(language, file string, preferred []string) bool {
	code := Code(language)
	if code == "" {
		return false
	}
	if file != "" {
		return code != file
	}
	return len(preferred) > 0 && !slices.Contains(preferred, code)
}
