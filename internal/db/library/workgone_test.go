package library_test

import (
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
)

// An expansion or enrich write aimed at a work that was removed meanwhile is a quiet no-op: no error to retry, no work stored.
func TestWritesIntoARemovedWorkAreQuietNoOps(t *testing.T) {
	opened, _ := newLibrary(t)
	people, franchises, identity := library.NewPeople(opened), library.NewFranchises(opened), library.NewIdentity(opened)
	const removed = 4242
	person, err := people.ResolvePerson(t.Context(), time.Unix(1, 0), library.PersonLink{
		Provider: "example", ExternalID: "p1", Person: library.PersonIdentity{Name: "Ada Example"},
	})
	if err != nil {
		t.Fatal(err)
	}
	writes := map[string]func() error{
		"credit":  func() error { return people.AddCredit(t.Context(), removed, person, "actor", 0) },
		"rating":  func() error { return people.SetRating(t.Context(), removed, "example", 7.5, 10, 1) },
		"aliases": func() error { return people.SetAliases(t.Context(), removed, "example", []string{"Other"}, 1) },
		"genres": func() error {
			return people.AssignGenres(t.Context(), removed, "film", []library.GenreLink{{Name: "Drama"}})
		},
		"franchise": func() error {
			_, err := franchises.Join(t.Context(), "movie", "example", "c1", "Saga", removed)
			return err
		},
		"provider":   func() error { return franchises.LinkWorkProviderID(t.Context(), removed, "example", "x1") },
		"relate":     func() error { return franchises.Relate(t.Context(), removed, removed+1) },
		"refineWork": func() error { return identity.RefineWork(t.Context(), 1, removed, nil, "2001-01-01", "Album") },
	}
	for name, write := range writes {
		if err := write(); err != nil {
			t.Errorf("%s into a removed work: %v, want nil", name, err)
		}
	}
}
