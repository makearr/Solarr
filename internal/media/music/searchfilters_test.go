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
	item := env.createSearchableWork(t, "Nosi Zada", "Devokavur", 2001, alwaysAcceptRules)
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
		return []indexer.RawItem{rawItem("guid-1", "Nosi Zada-Devokavur-2001-FLAC-BADGRP")}, nil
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

func TestSearchItem_AnIndexerLimitedToATagIsAskedOnlyForItemsCarryingIt(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Nosi Zada", "Devokavur", 2001, alwaysAcceptRules)
	people := library.NewPeople(env.library)
	tag, err := people.CreateTag(t.Context(), "Rare", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := library.NewTagPolicies(env.library).Replace(t.Context(), tag, library.TagPolicy{IndexerIDs: []int64{1}}); err != nil {
		t.Fatal(err)
	}
	asked := 0
	searcher := &fakeIndexerSearcher{responses: func(indexer.SearchRequest) ([]indexer.RawItem, error) {
		asked++
		return []indexer.RawItem{rawItem("guid-1", "Nosi Zada-Devokavur-2001-FLAC-GRP")}, nil
	}}
	search := env.search()
	conn := []music.IndexerConn{{ID: 1, Impl: "newznab", Client: searcher}}
	decisions := func() (searched, fed int) {
		result, err := search.SearchItem(t.Context(), item.ID, conn, env.clock.Now())
		if err != nil {
			t.Fatal(err)
		}
		feed, err := search.JudgeFeed(t.Context(), item.ID, conn[0], []indexer.RawItem{rawItem("guid-2", "Nosi Zada-Devokavur-2001-FLAC-GRP")}, env.clock.Now())
		if err != nil {
			t.Fatal(err)
		}
		return len(result.Decisions), len(feed.Decisions)
	}
	if searched, fed := decisions(); searched != 0 || fed != 0 || asked != 0 {
		t.Errorf("an untagged item = %d searched, %d fed, %d asked; want the indexer left alone", searched, fed, asked)
	}
	if err := people.SetUserTags(t.Context(), item.WorkID, "", []string{"Rare"}); err != nil {
		t.Fatal(err)
	}
	if searched, fed := decisions(); searched != 1 || fed != 1 {
		t.Errorf("a tagged item = %d searched, %d fed; want one each", searched, fed)
	}
}

func TestSearchItem_ATagsQualityProfileReplacesTheLibrarysButNotTheItemsOwn(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Nosi Zada", "Devokavur", 2001, alwaysAcceptRules)
	strict, err := env.settings.CreateQualityProfile(t.Context(), "no-mp3", rejectMP3Rules, `{}`)
	if err != nil {
		t.Fatal(err)
	}
	people := library.NewPeople(env.library)
	tag, err := people.CreateTag(t.Context(), "Archive", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	searcher := &fakeIndexerSearcher{responses: func(indexer.SearchRequest) ([]indexer.RawItem, error) {
		return []indexer.RawItem{rawItem("guid-1", "Nosi Zada-Devokavur-2001-MP3-GRP")}, nil
	}}
	search := env.search()
	outcome := func() model.Outcome {
		result, err := search.SearchItem(t.Context(), item.ID, []music.IndexerConn{{ID: 1, Impl: "newznab", Client: searcher}}, env.clock.Now())
		if err != nil || len(result.Decisions) != 1 {
			t.Fatalf("SearchItem = %d decisions, %v", len(result.Decisions), err)
		}
		return model.Outcome(result.Decisions[0].Decision.Outcome)
	}
	if got := outcome(); got != model.OutcomeAccept {
		t.Fatalf("by the library's profile = %q, want ACCEPT", got)
	}
	if err := library.NewTagPolicies(env.library).Replace(t.Context(), tag, library.TagPolicy{ProfileIDs: []int64{strict.ID}}); err != nil {
		t.Fatal(err)
	}
	if err := people.SetUserTags(t.Context(), item.WorkID, "", []string{"Archive"}); err != nil {
		t.Fatal(err)
	}
	if got := outcome(); got != model.OutcomeReject {
		t.Errorf("by the tag's profile = %q, want REJECT", got)
	}
	own, err := env.settings.CreateQualityProfile(t.Context(), "anything", alwaysAcceptRules, `{}`)
	if err != nil {
		t.Fatal(err)
	}
	if err := env.desired.SetProfileOverride(t.Context(), item.ID, &own.ID); err != nil {
		t.Fatal(err)
	}
	if got := outcome(); got != model.OutcomeAccept {
		t.Errorf("by the item's own profile = %q, want ACCEPT", got)
	}
}
