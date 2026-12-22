package music_test

import (
	"testing"

	"github.com/makearr/Solarr/internal/acquiring/indexer"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/media/music"
)

func TestSearchItem_HoldsReleasesAgainstTheArtistsRules(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Nosi Zada", "Discovery", 2001, alwaysAcceptRules)
	filters := library.NewReleaseFilters(env.library)
	artist, err := library.NewPeople(env.library).ResolvePerson(t.Context(), env.clock.Now(), library.PersonLink{
		Provider: "test", ExternalID: "Nosi Zada", Person: library.PersonIdentity{Name: "Nosi Zada"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := filters.ReplaceOfSubject(t.Context(), library.Subject{Type: "person", ID: artist}, []library.ReleaseFilter{
		{Kind: "group_deny", Value: "BADGRP"},
	}); err != nil {
		t.Fatal(err)
	}
	searcher := &fakeIndexerSearcher{responses: func(indexer.SearchRequest) ([]indexer.RawItem, error) {
		return []indexer.RawItem{rawItem("guid-1", "Nosi Zada-Discovery-2001-FLAC-BADGRP")}, nil
	}}
	search := env.search()
	search.ReleaseFilters = &filters
	outcome := func() model.Outcome {
		result, err := search.SearchItem(t.Context(), item.ID, []music.IndexerConn{{ID: 1, Impl: "newznab", Client: searcher}}, env.clock.Now())
		if err != nil || len(result.Decisions) != 1 {
			t.Fatalf("SearchItem = %d decisions, %v", len(result.Decisions), err)
		}
		return model.Outcome(result.Decisions[0].Decision.Outcome)
	}
	if got := outcome(); got != model.OutcomeReject {
		t.Errorf("a denied group of the artist = %q, want REJECT", got)
	}
	if err := filters.Replace(t.Context(), item.WorkID, []library.ReleaseFilter{{Kind: "prefer", Value: "FLAC", Score: 5}}); err != nil {
		t.Fatal(err)
	}
	if got := outcome(); got != model.OutcomeAccept {
		t.Errorf("an album with rules of its own = %q, want ACCEPT", got)
	}
}
