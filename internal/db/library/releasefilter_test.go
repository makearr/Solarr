package library_test

import (
	"reflect"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
)

func TestReleaseFilters_ReplaceMakesTheGivenRulesTheWholeSet(t *testing.T) {
	opened, _ := newLibrary(t)
	filters := library.NewReleaseFilters(opened)
	work := createWork(t, opened, "tv", "Invented Show")
	other := createWork(t, opened, "tv", "Invented Spinoff")

	first := []library.ReleaseFilter{
		{Kind: "must_contain", Value: "1080p"},
		{Prefix: "s02", Kind: "group_deny", Value: "FGT", IsRegex: true},
		{Kind: "prefer", Value: "NTb", Score: 10},
	}
	if err := filters.Replace(t.Context(), work.ID, first); err != nil {
		t.Fatal(err)
	}
	if err := filters.Replace(t.Context(), other.ID, first[:1]); err != nil {
		t.Fatal(err)
	}
	if got, err := filters.List(t.Context(), work.ID); err != nil || !reflect.DeepEqual(got, first) {
		t.Fatalf("list = %+v, %v; want %+v", got, err, first)
	}

	second := []library.ReleaseFilter{{Kind: "must_not_contain", Value: "H264"}}
	if err := filters.Replace(t.Context(), work.ID, second); err != nil {
		t.Fatal(err)
	}
	if got, _ := filters.List(t.Context(), work.ID); !reflect.DeepEqual(got, second) {
		t.Errorf("after replace = %+v, want %+v", got, second)
	}
	if got, _ := filters.List(t.Context(), other.ID); len(got) != 1 {
		t.Errorf("another work's rules = %+v, want them untouched", got)
	}
}

func TestReleaseFilters_AWorkWithoutRulesTakesThoseOfWhoItComesFrom(t *testing.T) {
	opened, _ := newLibrary(t)
	filters := library.NewReleaseFilters(opened)
	people := library.NewPeople(opened)
	album := createWork(t, opened, "music", "Invented Album")
	credited := func(name, role string) library.Subject {
		id, err := people.ResolvePerson(t.Context(), firstSeen, library.PersonLink{Provider: "test", ExternalID: name, Person: library.PersonIdentity{Name: name}})
		if err != nil {
			t.Fatal(err)
		}
		add := func() error { return people.AddLeadCredit(t.Context(), album.ID, id, role) }
		if role != "artist" {
			add = func() error { return people.AddCredit(t.Context(), album.ID, id, role, 0) }
		}
		if err := add(); err != nil {
			t.Fatal(err)
		}
		return library.Subject{Type: "person", ID: id}
	}
	lead := credited("Ada Vale", "artist")
	second := credited("Bo Quist", "artist")
	other := credited("Cy Marrow", "producer")
	rules := func(value string) []library.ReleaseFilter {
		return []library.ReleaseFilter{{Kind: "must_not_contain", Value: value}}
	}
	for subject, value := range map[library.Subject]string{lead: "one", second: "two", other: "three"} {
		if err := filters.ReplaceOfSubject(t.Context(), subject, rules(value)); err != nil {
			t.Fatal(err)
		}
	}
	values := func() []string {
		got, err := filters.ForWork(t.Context(), album.ID)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, filter := range got {
			out = append(out, filter.Value)
		}
		slices.Sort(out)
		return out
	}
	if got := values(); !slices.Equal(got, []string{"one", "two"}) {
		t.Fatalf("inherited = %v; want the artists' and not the producer's", got)
	}
	if err := filters.Replace(t.Context(), album.ID, rules("own")); err != nil {
		t.Fatal(err)
	}
	if got := values(); !slices.Equal(got, []string{"own"}) {
		t.Errorf("with rules of its own = %v, want those alone", got)
	}
	if err := filters.Replace(t.Context(), album.ID, nil); err != nil {
		t.Fatal(err)
	}
	if err := people.MergePeople(t.Context(), second.ID, other.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := filters.ListOfSubject(t.Context(), other); err != nil || len(got) != 2 {
		t.Errorf("the merged person keeps %+v, %v; want both rules", got, err)
	}
	for _, subject := range []library.Subject{lead, {Type: "person", ID: 999}, {Type: "organisation", ID: 999}} {
		known, err := filters.SubjectExists(t.Context(), subject)
		if err != nil || known != (subject == lead) {
			t.Errorf("SubjectExists(%+v) = %v, %v", subject, known, err)
		}
	}
}
