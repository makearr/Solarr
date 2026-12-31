package works

import (
	"context"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/acquiring/judge"
	"github.com/makearr/Solarr/internal/acquiring/releasefacts"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/match"
)

// FuzzyHeld is the one held work a claimed title reads as by the second comparison (match.FuzzyKey), asked only when
// no title matched it as written. agrees refuses a title whose year or kind contradicts; two works are none.
func FuzzyHeld(ctx context.Context, reader library.SeriesReader, mediaType string, categoryID int64, claimed []string, agrees func(library.SeriesTitle) bool) (int64, bool) {
	keys := make([]string, len(claimed))
	for i, title := range claimed {
		keys[i] = match.FuzzyKey(title)
	}
	titles, err := reader.TitlesReading(ctx, mediaType, categoryID, match.FuzzyKey, keys)
	if err != nil {
		return 0, false
	}
	wanted := map[string]bool{}
	for _, key := range keys {
		wanted[key] = true
	}
	canonical := map[int64]string{}
	for _, held := range titles {
		if held.Canonical {
			canonical[held.WorkID] = match.FuzzyKey(held.Title)
		}
	}
	found := int64(0)
	for _, held := range titles {
		key := match.FuzzyKey(held.Title)
		// An alias that is only part of the work's own title names other works as well.
		if !wanted[key] || !agrees(held) || !held.Canonical && key != canonical[held.WorkID] && strings.Contains(canonical[held.WorkID], key) {
			continue
		}
		if found != 0 && found != held.WorkID {
			return 0, false
		}
		found = held.WorkID
	}
	return found, found != 0
}

// fuzzyDistance is how far from exact a release read by the second comparison counts.
const fuzzyDistance = 0.1

// maxWiderQueries bounds what the second attempt asks each indexer, so their limits hold.
const maxWiderQueries = 3

// widerQueries asks for each name as written, without its subtitle and by its two longest words, leaving out what the
// first attempt asked already.
func widerQueries(names []string, asked [][]judge.Query) []judge.Query {
	done := map[string]bool{}
	for _, tier := range asked {
		for _, query := range tier {
			done[strings.ToLower(query.Text)] = true
		}
	}
	var terms []string
	for _, name := range names {
		terms = append(terms, name)
		if main, _, subtitled := strings.Cut(name, ":"); subtitled {
			terms = append(terms, main)
		}
	}
	for _, name := range names {
		terms = append(terms, longestWords(name, 2))
	}
	var queries []judge.Query
	for _, term := range terms {
		term = releasefacts.CleanQuery(term)
		// A term this short asks for half the index.
		if len([]rune(term)) < 4 || done[strings.ToLower(term)] || len(queries) == maxWiderQueries {
			continue
		}
		done[strings.ToLower(term)] = true
		queries = append(queries, judge.Query{Function: "search", Text: term})
	}
	return queries
}

// longestWords are the count longest words of name in their order, "" when it has no more than that.
func longestWords(name string, count int) string {
	words := strings.Fields(releasefacts.CleanQuery(name))
	if len(words) <= count {
		return ""
	}
	longest := slices.Clone(words)
	slices.SortStableFunc(longest, func(a, b string) int { return len([]rune(b)) - len([]rune(a)) })
	return strings.Join(slices.DeleteFunc(words, func(word string) bool { return !slices.Contains(longest[:count], word) }), " ")
}
