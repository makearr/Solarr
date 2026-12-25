package metaresolve_test

import (
	"maps"
	"testing"

	"github.com/makearr/Solarr/internal/metadata/metaresolve"
)

func TestResolve(t *testing.T) {
	values := []metaresolve.Value{
		{Field: "overview", Provider: "tmdb", Value: "Newer synopsis", FetchedAt: 9},
		{Field: "overview", Provider: metaresolve.ManualProvider, Value: "My synopsis", FetchedAt: 2},
		{Field: "status", Provider: "skyhook", Value: "continuing", FetchedAt: 1},
		{Field: "status", Provider: "tmdb", Value: "ended", FetchedAt: 5},
		{Field: "network", Provider: "tmdb", Value: "", FetchedAt: 8},
		{Field: "network", Provider: "skyhook", Value: "Northern Channel", FetchedAt: 3},
		{Field: "country", Provider: "tvmaze", Value: "gb", FetchedAt: 4},
		{Field: "country", Provider: "skyhook", Value: "ie", FetchedAt: 4},
		{Field: "logo", Provider: "skyhook", Value: "", FetchedAt: 1},
	}
	want := map[string]metaresolve.Value{
		"overview": values[1], // a person's own beats a newer provider value
		"status":   values[3], // the newest provider value
		"network":  values[5], // an empty value never wins
		"country":  values[7], // a tie goes to the provider's name
	}
	if got := metaresolve.Resolve(values); !maps.Equal(got, want) {
		t.Errorf("Resolve = %v, want %v", got, want)
	}
}

// A person's order beats newer answers, only for values the provider still delivers.
func TestResolveByRank(t *testing.T) {
	values := []metaresolve.Value{
		{Field: "status", Provider: "first", Value: "ended", FetchedAt: 10_000, Rank: 1},
		{Field: "status", Provider: "second", Value: "continuing", FetchedAt: 20_000, Rank: 2},
		{Field: "network", Provider: "first", Value: "Old Channel", FetchedAt: 1_000, Rank: 1},
		{Field: "network", Provider: "second", Value: "New Channel", FetchedAt: 19_000, Rank: 2},
		{Field: "country", Provider: "gone", Value: "gb", FetchedAt: 99_000},
		{Field: "country", Provider: "second", Value: "ie", FetchedAt: 20_000, Rank: 2},
		{Field: "overview", Provider: "first", Value: "Theirs", FetchedAt: 10_000, Rank: 1},
		{Field: "overview", Provider: metaresolve.ManualProvider, Value: "Mine", FetchedAt: 1},
	}
	want := map[string]metaresolve.Value{
		"status": values[0], "country": values[5], "overview": values[7],
		"network": values[3],
	}
	got := metaresolve.Resolve(values)
	if !maps.Equal(got, want) {
		t.Errorf("Resolve = %v, want %v", got, want)
	}
}
