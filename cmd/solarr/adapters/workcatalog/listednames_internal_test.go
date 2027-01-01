package workcatalog

import (
	"context"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/media"
)

type answering struct {
	media.Adding
	answers map[string][]media.AddCandidate
}

func (a answering) LookupWorks(_ context.Context, lookup media.AddLookup) ([]media.AddCandidate, error) {
	return a.answers[lookup.Query], nil
}

func TestASearchAlsoAsksTheNamesAListGivesTheTerm(t *testing.T) {
	adding := answering{answers: map[string][]media.AddCandidate{"Blue Harbor": {{Provider: "p", ExternalID: "1"}, {Provider: "p", ExternalID: "2"}}}}
	works := WorkAdding{ListedNames: func(context.Context, string, int64, string) ([]string, error) { return []string{"Blue Harbor"}, nil }}
	found := works.withListed(t.Context(), adding, media.AddLookup{Query: "Port Bleu"}, "film", []media.AddCandidate{{Provider: "p", ExternalID: "2"}})
	var ids []string
	for _, candidate := range found {
		ids = append(ids, candidate.ExternalID)
	}
	if want := []string{"2", "1"}; !slices.Equal(ids, want) {
		t.Fatalf("found %q, want %q", ids, want)
	}
}

func TestALookupThatFindsNothingAsksWithFewerWords(t *testing.T) {
	adding := answering{answers: map[string][]media.AddCandidate{"Blue Harbor": {{Provider: "p", ExternalID: "1"}}}}
	found, words := WorkAdding{}.looser(t.Context(), adding, media.AddLookup{Query: "Blue Harbor: Night Tide (2001)"}, "film")
	if len(found) != 1 || words != "Blue Harbor" {
		t.Errorf("found %d by %q, want one by %q", len(found), words, "Blue Harbor")
	}
	if found, words = (WorkAdding{}).looser(t.Context(), adding, media.AddLookup{Query: "Grey Meadow Road"}, "film"); found != nil || words != "" {
		t.Errorf("found %d by %q, want nothing", len(found), words)
	}
}

func TestAMistypedTermIsAskedAsTheHeldNameItResembles(t *testing.T) {
	adding := answering{answers: map[string][]media.AddCandidate{
		"Zorblats 2: The New Harbour":   {{Provider: "p", ExternalID: "1", Title: "Zorblats 2: The New Harbour"}},
		"The Seven Lanterns of Quillon": {{Provider: "p", ExternalID: "2", Title: "The Seven Lanterns of Quillon"}},
		// Words that answer with something else altogether.
		"Quiet Copper":  {{Provider: "p", ExternalID: "3", Title: "Quiet Copper Kettles"}},
		"Saltwind Reef": {{Provider: "p", ExternalID: "4", Title: "Saltwind Reef"}},
	}}
	works := WorkAdding{KnownNames: func(_ context.Context, _ string, _ int64, take func(string)) error {
		for _, name := range []string{"The Seven Lanterns of Quillon", "Zorblats 2: The New Harbour", "Saltwind Atlas", "Reef Walkers"} {
			take(name)
		}
		return nil
	}}
	for _, one := range []struct{ typed, words, id string }{
		{"Zorblatz 2 The New Harbsur", "Zorblats 2: The New Harbour", "1"},
		{"The Seven Lanterns of Quillon Marsh Adventure", "The Seven Lanterns of Quillon", "2"},
		// Only the words some held name has are asked.
		{"Saltwind Xx Reef", "Saltwind Reef", "4"},
		{"Quiet Copper Meridian Nobody", "", ""},
	} {
		found, words := works.looser(t.Context(), adding, media.AddLookup{Query: one.typed}, "film")
		id := ""
		if len(found) > 0 {
			id = found[0].ExternalID
		}
		if words != one.words || id != one.id {
			t.Errorf("%q: found %q by %q, want %q by %q", one.typed, id, words, one.id, one.words)
		}
	}
}
