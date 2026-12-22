package adapters

import (
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/media/tv"
)

func TestContinuedOfTakesNoneOfSeveralChoices(t *testing.T) {
	choice := func(id string) library.Candidate {
		return library.Candidate{Provider: tv.ProviderContinued, ExternalID: id}
	}
	if group, parts := continuedOf(library.Row{Candidates: []library.Candidate{choice("9:2:4")}}); group != 2 || len(parts) != 1 || parts[0] != 4 {
		t.Errorf("one candidate: %d %v, want 2 [4]", group, parts)
	}
	if group, parts := continuedOf(library.Row{Candidates: []library.Candidate{choice("9:1:1"), choice("9:1:3")}}); group != 0 || parts != nil {
		t.Errorf("two readings: %d %v, want none", group, parts)
	}
}
