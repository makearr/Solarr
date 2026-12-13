package book

import (
	"context"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/metadata/openlibrary"
	"github.com/makearr/Solarr/internal/platform/clock"
)

type fakeAuthors map[string]openlibrary.Author

func (f fakeAuthors) Author(_ context.Context, id string) (openlibrary.Author, error) {
	return f[id], nil
}

func TestAnAuthorGainsTheIDsOpenLibraryKnowsThemByElsewhere(t *testing.T) {
	opened := openFollowLibrary(t)
	people := library.NewPeople(opened)
	author, err := people.ResolvePerson(t.Context(), clock.NewFakeAtEpoch().Now(), library.PersonLink{
		Provider: ProviderOpenLibraryAuthor, ExternalID: "OL2001A", Person: library.PersonIdentity{Name: "Mara Quell"},
	})
	if err != nil {
		t.Fatal(err)
	}
	personID := author
	profiles := AuthorProfiles{People: people, Source: fakeAuthors{"OL2001A": {RemoteIDs: map[string]string{"wikidata": "Q4242", "goodreads": "77", "lccn": "n1"}}}}
	if err := profiles.Read(t.Context(), personID); err != nil {
		t.Fatal(err)
	}
	for provider, want := range map[string]string{"wikidata": "Q4242", "goodreads:author": "77"} {
		if got, found, _ := people.ExternalIDFor(t.Context(), personID, provider); !found || got != want {
			t.Errorf("%s = %q (%v), want %q", provider, got, found, want)
		}
	}
	if _, found, _ := people.ExternalIDFor(t.Context(), personID, "lccn"); found {
		t.Error("an id no page is known for was kept")
	}
}
