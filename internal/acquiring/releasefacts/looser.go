package releasefacts

import (
	"regexp"
	"slices"
	"strings"
)

// maxLooser bounds how often a lookup asks its sources again.
const maxLooser = 3

// typedYear is a year or a bracketed remark at the end of typed words.
var typedYear = regexp.MustCompile(`\s*(?:\([^()]*\)|\[[^][]*\]|\b(?:19|20)\d\d)\s*$`)

// LooserQueries are what a lookup that found nothing for the typed words asks next, one thing loosened at a time:
// without the year, without the subtitle, without the article, by the two longest words. An address or an id has none.
func LooserQueries(typed string) []string {
	typed = strings.TrimSpace(typed)
	if strings.Contains(typed, "://") || !strings.Contains(typed, " ") {
		return nil
	}
	bare := typedYear.ReplaceAllString(typed, "")
	main := bare
	for _, mark := range []string{": ", " - "} {
		main, _, _ = strings.Cut(main, mark)
	}
	unarticled := bare
	if first, rest, ok := strings.Cut(bare, " "); ok && slices.Contains([]string{"the", "a", "an"}, strings.ToLower(first)) {
		unarticled = rest
	}
	var queries []string
	done := map[string]bool{strings.ToLower(typed): true}
	for _, term := range []string{bare, main, unarticled, LongestWords(bare, 2)} {
		term = strings.TrimSpace(term)
		if len([]rune(term)) < 4 || done[strings.ToLower(term)] || len(queries) == maxLooser {
			continue
		}
		done[strings.ToLower(term)] = true
		queries = append(queries, term)
	}
	return queries
}

// LongestWords are the count longest words of name in their order, "" when it has no more than that.
func LongestWords(name string, count int) string {
	words := strings.Fields(CleanQuery(name))
	if len(words) <= count {
		return ""
	}
	longest := slices.Clone(words)
	slices.SortStableFunc(longest, func(a, b string) int { return len([]rune(b)) - len([]rune(a)) })
	return strings.Join(slices.DeleteFunc(words, func(word string) bool { return !slices.Contains(longest[:count], word) }), " ")
}

// FewerWords are guesses for typed words that found nothing: only those some name Solarr holds also has, then the
// leading half. Their answers have to be checked against what was typed.
func FewerWords(typed string, known func(word string) bool) []string {
	words := strings.Fields(CleanQuery(typedYear.ReplaceAllString(strings.TrimSpace(typed), "")))
	if strings.Contains(typed, "://") || len(words) < 3 {
		return nil
	}
	held := slices.DeleteFunc(slices.Clone(words), func(word string) bool { return !known(strings.ToLower(word)) })
	queries := []string{}
	if len(held) > 1 && len(held) < len(words) {
		queries = append(queries, strings.Join(held, " "))
	}
	return append(queries, strings.Join(words[:(len(words)+1)/2], " "))
}
