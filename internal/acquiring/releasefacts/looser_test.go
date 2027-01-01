package releasefacts_test

import (
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/acquiring/releasefacts"
)

func TestLooserQueriesLoosenOneThingAtATime(t *testing.T) {
	for typed, want := range map[string][]string{
		"The Amber Harbour: Night Ferry (1999)": {"The Amber Harbour: Night Ferry", "The Amber Harbour", "Amber Harbour: Night Ferry"},
		"Amber Harbour - Night Ferry":           {"Amber Harbour"},
		"Quiet Orchard Ledger 2004":             {"Quiet Orchard Ledger", "Orchard Ledger"},
		"1984":                                  nil,
		"Lantern":                               nil,
		"tmdb:12345":                            nil,
		"https://example.org/title/12":          nil,
	} {
		if got := releasefacts.LooserQueries(typed); !slices.Equal(got, want) {
			t.Errorf("LooserQueries(%q) = %q, want %q", typed, got, want)
		}
	}
}
