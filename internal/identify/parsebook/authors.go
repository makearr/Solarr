package parsebook

import (
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/makearr/Solarr/internal/identify/releasename"
	"github.com/makearr/Solarr/internal/identify/titlekey"
)

var (
	nameSuffixes = []string{"jr", "sr", "ii", "iii", "iv", "phd", "md"}
	// nameParticles belong to the surname that follows them ("Le Mot").
	nameParticles = []string{"de", "del", "der", "di", "du", "la", "le", "van", "von"}
	// notGiven are words before a surname that are no given name.
	notGiven = []string{"a", "an", "and", "by", "dr", "of", "prof", "sir", "the", "und", "with"}
	// fieldRe splits a release name into its fields, one of which names the author.
	fieldRe = regexp.MustCompile(`(?i)\s*(?:-|[\[\](){},;/|"]|\sby\s)\s*`)
)

// nameWords are a person's name as its words: suffixes gone and "Last, First" turned round.
func nameWords(name string) []string {
	if last, first, turned := strings.Cut(name, ","); turned && !strings.Contains(first, ",") {
		if words := strings.Fields(titlekey.Fold(first, titlekey.Words)); len(words) > 0 && !slices.Contains(nameSuffixes, words[0]) {
			name = first + " " + last
		}
	}
	words := strings.Fields(titlekey.Fold(name, titlekey.Words))
	for len(words) > 1 && slices.Contains(nameSuffixes, words[len(words)-1]) {
		words = words[:len(words)-1]
	}
	return words
}

// AuthorKey is what two spellings of one author's name share: "Marrow, J.K.", "J. K. Marrow" and "JK Marrow".
func AuthorKey(name string) string {
	var joined []string
	initials := false
	for _, word := range nameWords(name) {
		single := len([]rune(word)) == 1
		if single && initials {
			joined[len(joined)-1] += word
		} else {
			joined = append(joined, word)
		}
		initials = single
	}
	return strings.Join(joined, " ")
}

// WriterKey is what two spellings of one writer share when their people are to be merged: stricter than AuthorKey, as a
// merge cannot be guessed at. Initials written as such stay apart from a short name ("A. L. Stone", "Al Stone"), and a
// suffix tells a son from a father. A name of one word has none.
func WriterKey(name string) string {
	if last, first, turned := strings.Cut(name, ","); turned && !strings.Contains(first, ",") {
		if words := strings.Fields(titlekey.Fold(first, titlekey.Words)); len(words) > 0 && !slices.Contains(nameSuffixes, words[0]) && words[0] != "ph" {
			name = first + " " + last
		}
	}
	// Only a name that is not all capitals tells initials by them.
	cased := strings.ContainsFunc(name, unicode.IsLower)
	tokens := strings.FieldsFunc(name, func(r rune) bool { return r == ' ' || r == '.' || r == ',' })
	suffix := ""
	for len(tokens) > 1 {
		last := titlekey.Fold(tokens[len(tokens)-1], titlekey.Words)
		if !slices.Contains(nameSuffixes, last) && last != "d" {
			break
		}
		// A degree ("PhD", "Ph.D.") names no other person.
		if slices.Contains([]string{"jr", "sr", "ii", "iii", "iv"}, last) {
			suffix = " /" + last
		}
		if tokens = tokens[:len(tokens)-1]; last == "d" && len(tokens) > 1 && strings.EqualFold(tokens[len(tokens)-1], "ph") {
			tokens = tokens[:len(tokens)-1]
		}
	}
	var out []string
	initials := false
	for i, token := range tokens {
		word := titlekey.Fold(token, titlekey.Words)
		if word == "" {
			continue
		}
		capitals := cased && i < len(tokens)-1 && len([]rune(token)) <= 3 && !strings.ContainsFunc(token, func(r rune) bool { return !unicode.IsUpper(r) })
		initial := len([]rune(word)) == 1 || capitals
		switch {
		case initial && initials:
			out[len(out)-1] += word
		case initial:
			out = append(out, "#"+word)
		default:
			out = append(out, word)
		}
		initials = initial
	}
	if len(out) < 2 {
		return ""
	}
	return strings.Join(out, " ") + suffix
}

// surnameOf is the surname among a name's words and how many words it takes.
func surnameOf(words []string) (string, int) {
	from := len(words) - 1
	for from > 1 && slices.Contains(nameParticles, words[from-1]) {
		from--
	}
	return strings.Join(words[from:], " "), len(words) - from
}

// NamesAuthor says cleaned words (spaced at both ends) name the author: in full, or by surname of four letters or more.
func NamesAuthor(words, author string) bool {
	parts := nameWords(author)
	if len(parts) == 0 {
		return false
	}
	full := strings.Join(parts, " ")
	if strings.Contains(words, " "+full+" ") || strings.Contains(words, " "+AuthorKey(author)+" ") {
		return true
	}
	if len(parts) > 1 && strings.Contains(words, " "+strings.Join(parts, "")+" ") {
		return true
	}
	surname, length := surnameOf(parts)
	// "Le Mot, Jane" is the name in full, however short the surname.
	if length < len(parts) && strings.Contains(words, " "+surname+" "+parts[0]+" ") {
		return true
	}
	return len([]rune(surname)) >= 4 && strings.Contains(words, " "+surname+" ")
}

// OtherAuthor says the name names somebody else of an author's surname ("Brian Writer" for "Jane Writer"), and none of
// the authors. Only a field of the name that is a person's name alone counts, never the title's own words.
func OtherAuthor(name, title string, authors []string) bool {
	name = releasename.Plain(name)
	spaced := dotsToSpaces(name)
	words := " " + strings.Join(strings.Fields(titlekey.Fold(spaced, titlekey.Words)), " ") + " "
	titleWords := strings.Fields(titlekey.Fold(title, titlekey.Words))
	var fields [][]string
	for _, field := range fieldRe.Split(spaced, -1) {
		fields = append(fields, strings.Fields(titlekey.Fold(field, titlekey.Words)))
	}
	other := false
	for _, author := range authors {
		ours := nameWords(author)
		if len(ours) < 2 {
			continue
		}
		if strings.Contains(words, " "+strings.Join(ours, " ")+" ") {
			return false
		}
		surname, length := surnameOf(ours)
		for _, field := range fields {
			if len(field) <= length || strings.Join(field[len(field)-length:], " ") != surname {
				continue
			}
			given := field[:len(field)-length]
			switch {
			case len(given) > 2 || slices.ContainsFunc(given, func(word string) bool {
				return slices.Contains(notGiven, word) || slices.Contains(titleWords, word) || strings.ContainsAny(word, "0123456789")
			}):
			case sameGiven(given, ours[:len(ours)-length]):
				return false
			default:
				other = true
			}
		}
	}
	return other
}

// sameGiven says two sets of given names can be one person's: a name, an initial or the initials written together.
func sameGiven(theirs, ours []string) bool {
	initials := func(words []string) string {
		var out strings.Builder
		for _, word := range words {
			out.WriteString(string([]rune(word)[:1]))
		}
		return out.String()
	}
	if joined := strings.Join(theirs, ""); joined == strings.Join(ours, "") || joined == initials(ours) || strings.Join(ours, "") == initials(theirs) {
		return true
	}
	// Their first word or a name written out decides: a middle initial that happens to fit says nothing.
	for i, their := range theirs {
		if i > 0 && len(their) < 3 {
			continue
		}
		if slices.ContainsFunc(ours, func(our string) bool {
			short, long := their, our
			if len(short) > len(long) {
				short, long = long, short
			}
			return strings.HasPrefix(long, short) && (len(short) == 1 || len(short) >= 3)
		}) {
			return true
		}
	}
	return false
}
