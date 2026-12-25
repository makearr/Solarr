// Package metaresolve picks the effective value of a work's metadata field from what its providers stored (ADR-8).
// A person's own value beats every provider (Invariant 13), then the providers' order where one is stored, then the newest. No I/O.
package metaresolve

// ManualProvider is the provider of a value a person set; a provider refresh never writes it.
const ManualProvider = "__manual__"

// currentWithin is how much older than its provider's last write a value may be and still count as what it says now.
const currentWithin = 3600

// unranked sorts behind every place in a person's order.
const unranked = 999999

// Value is one provider's stored value for one field.
type Value struct {
	Field     string
	Provider  string
	Value     string
	FetchedAt int64
	// Rank is the provider's place in the library's order, 1 first; 0 has none.
	Rank int64
}

// Resolve picks each field's value from the rows of one work. An empty value never wins: clearing a person's value returns
// the field to its providers, and a provider without the field does not blank it. A value its provider no longer delivers
// loses its place in the order.
func Resolve(values []Value) map[string]Value {
	latest := make(map[string]int64)
	for _, value := range values {
		latest[value.Provider] = max(latest[value.Provider], value.FetchedAt)
	}
	resolved := make(map[string]Value)
	for _, value := range values {
		if value.Value == "" {
			continue
		}
		if value.FetchedAt < latest[value.Provider]-currentWithin {
			value.Rank = 0
		}
		if have, found := resolved[value.Field]; !found || Wins(value, have) {
			resolved[value.Field] = value
		}
	}
	return resolved
}

// Wins says whether a beats b for the same field: a person's own, then the higher rank, then the newest, then the
// provider's name.
func Wins(a, b Value) bool {
	if manualA, manualB := a.Provider == ManualProvider, b.Provider == ManualProvider; manualA != manualB {
		return manualA
	}
	if rankA, rankB := placeOf(a), placeOf(b); rankA != rankB {
		return rankA < rankB
	}
	if a.FetchedAt != b.FetchedAt {
		return a.FetchedAt > b.FetchedAt
	}
	return a.Provider < b.Provider
}

func placeOf(value Value) int64 {
	if value.Rank <= 0 {
		return unranked
	}
	return value.Rank
}

// OrderSQL is Wins as an ORDER BY over the work_field rows aliased alias, for a reader that picks in SQL. The rank is the
// best of the libraries holding the work; while none is stored the first test keeps the rest from being run per row.
func OrderSQL(alias string) string {
	a := alias + "."
	return "(" + a + "provider = '" + ManualProvider + "') DESC, " +
		"CASE WHEN EXISTS (SELECT 1 FROM provider_rank) THEN COALESCE((SELECT MIN(pr.rank) FROM provider_rank pr WHERE pr.provider = " + a + "provider" +
		" AND EXISTS (SELECT 1 FROM desired_item pd WHERE pd.work_id = " + a + "work_id AND pd.category_id = pr.category_id)" +
		" AND " + a + "fetched_at >= (SELECT MAX(px.fetched_at) - 3600 FROM work_field px WHERE px.work_id = " + a + "work_id AND px.provider = " + a + "provider)), 999999) ELSE 0 END, " +
		a + "fetched_at DESC, " + a + "provider"
}
