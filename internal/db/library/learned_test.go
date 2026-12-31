package library_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/learned"
	"github.com/makearr/Solarr/internal/identify/model"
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

func TestLearned_Kin(t *testing.T) {
	opened, _ := newLibrary(t)
	for _, statement := range []string{
		`INSERT INTO person (id, name, sort_name, added_at) VALUES (1, 'Ada Invented', 'Invented, Ada', 0)`,
		`INSERT INTO work (id, media_type, canonical_title, sort_title, added_at, updated_at, lead_person_id) VALUES
			(1, 'movie', 'One', 'One', 0, 0, NULL), (2, 'movie', 'Two', 'Two', 0, 0, NULL), (3, 'movie', 'Three', 'Three', 0, 0, 1),
			(4, 'movie', 'Four', 'Four', 0, 0, 1)`,
		`INSERT INTO work_external_id (provider, external_id, work_id, first_seen_at) VALUES ('p', '2', 2, 0)`,
		`INSERT INTO collection (id, media_type, name, kind, source, added_at) VALUES (1, 'movie', 'Saga', 'franchise', 's', 0),
			(2, 'movie', 'Mine', 'custom', 'user', 0)`,
		`INSERT INTO collection_member (collection_id, work_id, part_id, ord) VALUES (1, 1, 0, 1), (1, 2, 0, 2), (2, 1, 0, 1), (2, 3, 0, 2)`,
	} {
		if _, err := opened.WriteDB().ExecContext(context.Background(), statement); err != nil {
			t.Fatal(err)
		}
	}
	three, four := int64(3), int64(4)
	candidates := []model.Identification{
		{ExternalID: &model.ExternalID{Provider: "p", ExternalID: "2"}}, {WorkID: &three}, {WorkID: &four},
		{ExternalID: &model.ExternalID{Provider: "p", ExternalID: "unknown"}},
	}
	got, err := library.NewLearned(opened).Kin(context.Background(), candidates, []int64{1, 4})
	if err != nil {
		t.Fatal(err)
	}
	// A person's own collection (2) says nothing; the maker is shared with another work only.
	if want := []learned.Tie{{Related: true}, {Maker: true}, {}, {}}; !reflect.DeepEqual(got, want) {
		t.Errorf("ties = %+v, want %+v", got, want)
	}
}
