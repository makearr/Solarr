package knownfor

import (
	"context"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/platform/clock"
)

type fakeLabels map[string]string

func (f fakeLabels) Labels(context.Context, []string) (map[string]string, error) { return f, nil }

func TestScriptsDiffer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"Иван Петров", "Ivan Petrov", true},
		{"田中 太郎", "Taro Tanaka", true},
		{"Ivan Petrov", "I. Petrov", false},
		{"Ivan Petrov", "Zoé Marchand", false},
		{"", "Ivan Petrov", false},
	} {
		if got := scriptsDiffer(c.a, c.b); got != c.want {
			t.Errorf("scriptsDiffer(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

func TestDisplayNames_ANativeScriptNameFollowsTheMetadataLanguageUnlessTyped(t *testing.T) {
	opened := openLibrary(t)
	people := library.NewPeople(opened)
	now := clock.NewFakeAtEpoch().Now()
	resolve := func(external, name string) int64 {
		id, err := people.ResolvePerson(t.Context(), now, library.PersonLink{Provider: "openlibrary:author", ExternalID: external, Person: library.PersonIdentity{Name: name}})
		if err != nil {
			t.Fatal(err)
		}
		if err := people.AddExternalID(t.Context(), id, library.ProviderWikidata, "Q"+external); err != nil {
			t.Fatal(err)
		}
		return id
	}
	native := resolve("1", "Иван Петров")
	same := resolve("2", "Ivan Petrov")
	typed := resolve("3", "Иван Орлов")
	if err := people.Edit(t.Context(), typed, library.PersonEdit{Name: "Иван О."}); err != nil {
		t.Fatal(err)
	}
	reader := DisplayNames{People: people, Source: fakeLabels{"Q1": "Ivan Petrov", "Q2": "Ivan Petrov", "Q3": "Ivan Orlov"}}
	for _, id := range []int64{native, same, typed} {
		if err := reader.Read(t.Context(), id); err != nil {
			t.Fatal(err)
		}
	}
	for id, want := range map[int64]string{native: "Ivan Petrov", same: "Ivan Petrov", typed: "Иван О."} {
		if got, _ := people.Name(t.Context(), id); got != want {
			t.Errorf("person %d is %q, want %q", id, got, want)
		}
	}
}
