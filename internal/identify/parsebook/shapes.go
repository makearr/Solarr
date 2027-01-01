package parsebook

import (
	"regexp"
	"slices"
	"strings"
)

var (
	// isbnWritten is an ISBN-13 with or without hyphens, or an ISBN-10 that is hyphenated or labelled.
	isbnWritten = regexp.MustCompile(`(?i)\b(?:97[89](?:[- ]?[0-9]){10}|isbn(?:-1[03])?[: ]*[0-9](?:[- ]?[0-9]){8}[- ]?[0-9X]|[0-9]{1,5}-[0-9]{2,7}-[0-9]{1,6}-[0-9X])\b`)
	isbnLabel   = regexp.MustCompile(`(?i)^isbn(?:-1[03])?[: ]*`)
	// postedFile is the file a usenet subject names ("[01/45] - "Name.rar" yEnc").
	postedFile = regexp.MustCompile(`"([^"]+)"[^"]*\byEnc\b`)
	// sceneTagWords mark the technical half of a scene name joined by hyphens alone.
	sceneTagRe = regexp.MustCompile(`(?i)^(?:audiobook|abook|ebook|retail|web)$`)
)

// sceneLanguage is a scene name's two-letter language between its separators ("-DE-AUDIOBOOK", "WEB-DE-2020").
var sceneLanguage = regexp.MustCompile(`[-._](DE|FR|ES|IT|NL|PL)[-._](?i:audiobook|abook|ebook|epub|mobi|web|retail|cd|m4b|mp3|(?:19|20)\d\d)\b|(?i:web|audiobook|abook|ebook)[-._](DE|FR|ES|IT|NL|PL)[-._]`)

// languageOfScene is the language a scene name tags itself with, empty when it does not.
func languageOfScene(name string) string {
	if found := sceneLanguage.FindStringSubmatch(name); found != nil {
		return strings.ToLower(found[1] + found[2])
	}
	return ""
}

// readISBN is the ISBN-13 a name writes, checksum checked, and the words that wrote it.
func readISBN(name string) (isbn, written string) {
	for _, found := range isbnWritten.FindAllString(name, -1) {
		digits := strings.ToUpper(strings.NewReplacer("-", "", " ", "").Replace(isbnLabel.ReplaceAllString(found, "")))
		switch {
		case len(digits) == 13 && checkDigit13(digits[:12]) == digits[12]:
			return digits, found
		case len(digits) == 10 && validISBN10(digits):
			return "978" + digits[:9] + string(checkDigit13("978"+digits[:9])), found
		}
	}
	return "", ""
}

func checkDigit13(twelve string) byte {
	sum := 0
	for i := range len(twelve) {
		sum += int(twelve[i]-'0') * (1 + 2*(i%2))
	}
	return byte('0' + (10-sum%10)%10)
}

func validISBN10(digits string) bool {
	sum := 0
	for i := range len(digits) {
		value := int(digits[i] - '0')
		if digits[i] == 'X' {
			if i != 9 {
				return false
			}
			value = 10
		}
		sum += value * (10 - i)
	}
	return sum%11 == 0
}

// hyphenScene reads "Author-Title-AUDIOBOOK-WEB-DE-2020-GRP", a scene name whose fields only hyphens part, as the
// spaced form the rest reads; ok is false for any other name.
func hyphenScene(name string) (spaced, group string, ok bool) {
	if strings.Contains(name, " ") {
		return "", "", false
	}
	fields := strings.Split(name, "-")
	if len(fields) < 4 {
		return "", "", false
	}
	tag := slices.IndexFunc(fields, sceneTagRe.MatchString)
	if tag < 2 {
		return "", "", false
	}
	words := strings.NewReplacer("_", " ", ".", " ")
	spaced = words.Replace(fields[0]) + " - " + words.Replace(strings.Join(fields[1:tag], " ")) + " (" + strings.Join(fields[tag:len(fields)-1], " ") + ")"
	return spaced, fields[len(fields)-1], true
}
