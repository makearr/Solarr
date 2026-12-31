package library_test

import (
	"context"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/learned"
)

func TestLearned_Teach(t *testing.T) {
	opened, _ := newLibrary(t)
	ctx := context.Background()
	rules := library.NewLearned(opened)
	correction := library.Teaching{
		CategoryID: 1, Names: []string{"Harbour.Lights.2001.1080p.BluRay.mkv"}, Provider: "tmdb", ExternalID: "7", Origin: learned.OriginReview,
	}
	teach := func(c library.Teaching) {
		t.Helper()
		if err := rules.Teach(ctx, opened.Now(), c); err != nil {
			t.Fatal(err)
		}
	}
	teach(correction)
	// The newest word wins.
	correction.ExternalID = "8"
	teach(correction)
	held, err := rules.Lookup(ctx, 1, []string{"harbour lights 2001 1080p bluray", "harbour lights 2001"})
	if err != nil {
		t.Fatal(err)
	}
	if len(held) != 2 || held[0].ExternalID != "8" || held[0].Kind != learned.KindName || held[1].Kind != learned.KindPattern {
		t.Fatalf("rules = %+v", held)
	}
	if other, err := rules.Lookup(ctx, 2, []string{"harbour lights 2001"}); err != nil || len(other) != 0 {
		t.Fatalf("another library sees %+v, %v", other, err)
	}

	// The same correction in a second library suggests a rule for all, which holds only once confirmed.
	correction.CategoryID = 2
	teach(correction)
	all, err := rules.List(ctx, learned.Filter{}, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	var suggested []learned.Rule
	for _, rule := range all {
		if rule.State == learned.StateSuggested {
			suggested = append(suggested, rule)
		}
	}
	if len(suggested) != 2 || suggested[0].CategoryID != nil {
		t.Fatalf("suggested = %+v", suggested)
	}
	if third, err := rules.Lookup(ctx, 3, []string{"harbour lights 2001"}); err != nil || len(third) != 0 {
		t.Fatalf("a suggestion applies: %+v, %v", third, err)
	}
	if found, err := rules.List(ctx, learned.Filter{State: learned.StateSuggested, Words: "HARBOUR"}, 0, 100); err != nil || len(found) != 2 {
		t.Fatalf("filtered = %+v, %v", found, err)
	}
	if found, err := rules.List(ctx, learned.Filter{CategoryID: 2}, 0, 100); err != nil || len(found) != 2 {
		t.Fatalf("one library = %+v, %v", found, err)
	}
	if err := rules.Answer(ctx, suggested[0].ID, true); err != nil {
		t.Fatal(err)
	}
	if third, err := rules.Lookup(ctx, 3, []string{"harbour lights 2001", "harbour lights 2001 1080p bluray"}); err != nil || len(third) != 1 {
		t.Fatalf("a confirmed rule does not apply: %+v, %v", third, err)
	}
	if err := rules.Forget(ctx, suggested[0].ID); err != nil {
		t.Fatal(err)
	}
	if third, err := rules.Lookup(ctx, 3, []string{"harbour lights 2001"}); err != nil || len(third) != 0 {
		t.Fatalf("an undone rule still applies: %+v, %v", third, err)
	}
}
