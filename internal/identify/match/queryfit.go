package match

import (
	"cmp"
	"slices"
	"strings"
)

// How a title answers typed words, the lower the better.
const (
	// QueryNamed is a title that is the words.
	QueryNamed = iota
	// QueryBegun starts with them, or is written in a script they cannot be compared with, which is no evidence either way.
	QueryBegun
	// QueryOther is every other hit.
	QueryOther
)

// QueryFit orders the hits of a search by name: a source may list them by any order of its own.
func QueryFit(query, title string) int {
	penalty, known := Compare(query, title)
	switch {
	case !known:
		return QueryBegun
	case penalty == 0:
		return QueryNamed
	}
	wanted := strings.ReplaceAll(normalizeTitle(query), " ", "")
	if wanted == "" {
		return QueryOther
	}
	// The words must end where one of the title's does: "Spider" does not begin "Spiders".
	opening := ""
	for _, word := range strings.Fields(normalizeTitle(title)) {
		if opening += word; len(opening) >= len(wanted) {
			break
		}
	}
	if opening == wanted {
		return QueryBegun
	}
	return QueryOther
}

// ByQueryFit orders hits by how their titles answer the typed words; equal ones keep the order they came in.
func ByQueryFit[T any](hits []T, query string, title func(T) string) {
	slices.SortStableFunc(hits, func(a, b T) int { return cmp.Compare(QueryFit(query, title(a)), QueryFit(query, title(b))) })
}
