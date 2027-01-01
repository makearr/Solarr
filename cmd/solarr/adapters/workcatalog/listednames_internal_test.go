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
	found, words := WorkAdding{}.looser(t.Context(), adding, media.AddLookup{Query: "Blue Harbor: Night Tide (2001)"})
	if len(found) != 1 || words != "Blue Harbor" {
		t.Errorf("found %d by %q, want one by %q", len(found), words, "Blue Harbor")
	}
	if found, words = (WorkAdding{}).looser(t.Context(), adding, media.AddLookup{Query: "Grey Meadow Road"}); found != nil || words != "" {
		t.Errorf("found %d by %q, want nothing", len(found), words)
	}
}
