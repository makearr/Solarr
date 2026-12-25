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

// A person's order beats newer answers; without a place the newest wins.
func TestResolveByPlace(t *testing.T) {
	values := []metaresolve.Value{
		{Field: "status", Provider: "first", Value: "ended", FetchedAt: 1, Place: 1},
		{Field: "status", Provider: "second", Value: "continuing", FetchedAt: 2, Place: 2},
		{Field: "country", Provider: "gone", Value: "gb", FetchedAt: 9, Place: metaresolve.Unplaced},
		{Field: "country", Provider: "second", Value: "ie", FetchedAt: 2, Place: 2},
		{Field: "network", Provider: "gone", Value: "Old Channel", FetchedAt: 9},
		{Field: "network", Provider: "other", Value: "New Channel", FetchedAt: 10, Place: metaresolve.Unplaced},
		{Field: "overview", Provider: "first", Value: "Theirs", FetchedAt: 10, Place: 1},
		{Field: "overview", Provider: metaresolve.ManualProvider, Value: "Mine", FetchedAt: 1},
	}
	want := map[string]metaresolve.Value{"status": values[0], "country": values[3], "network": values[5], "overview": values[7]}
	if got := metaresolve.Resolve(values); !maps.Equal(got, want) {
		t.Errorf("Resolve = %v, want %v", got, want)
	}
}

func TestOrderSQL(t *testing.T) {
	want := "(f.provider = '__manual__') DESC, f.place, f.fetched_at DESC, f.provider"
	if got := metaresolve.OrderSQL("f"); got != want {
		t.Errorf("OrderSQL = %q, want %q", got, want)
	}
}
