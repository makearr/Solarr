package book

import (
	"context"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/metadata/hardcover"
	"github.com/makearr/Solarr/internal/metadata/openlibrary"
)

func TestAnAuthorsOtherBooksAreTheirsAndNotHeld(t *testing.T) {
	works := AuthorWorks{Format: Ebook, Source: &fakeOpenLibrary{}}
	got, _, err := works.otherBooks(t.Context(), "Mara Quell", "", map[string]bool{foldTitle("The Lantern Keeper"): true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	titles := []string{}
	for _, one := range got {
		titles = append(titles, one.Title)
	}
	if want := []string{"The Glass Orchard"}; !slices.Equal(titles, want) {
		t.Errorf("other books = %v, want %v", titles, want)
	}
	if got[0].Kind != "book" || got[0].ExternalID != "OL1002W" || got[0].PosterURL == "" {
		t.Errorf("entry = %+v, want an Open Library book with its cover", got[0])
	}
}

func TestFoldTitle_AccentsAndAmpersandsReadAlike(t *testing.T) {
	for _, pair := range [][2]string{{"Les Misérables", "Les Miserables"}, {"Pride & Prejudice", "Pride and Prejudice"}} {
		if a, b := foldTitle(pair[0]), foldTitle(pair[1]); a != b {
			t.Errorf("foldTitle(%q) = %q, foldTitle(%q) = %q, want one key", pair[0], a, pair[1], b)
		}
	}
}

type fakeHardcoverAuthor []hardcover.AuthorBook

func (f fakeHardcoverAuthor) AuthorBooks(context.Context, string, int) ([]hardcover.AuthorBook, error) {
	return f, nil
}

func TestAnAuthorsBooksLeaveOutTranslationsAndGainTheSecondProvidersBooks(t *testing.T) {
	source := &fakeOpenLibrary{works: []openlibrary.Doc{
		{Key: "/works/OL1W", Title: "The Glass Orchard", FirstPublishYear: 1991, Languages: []string{"eng", "spa"}},
		{Key: "/works/OL2W", Title: "El Huerto de Cristal", FirstPublishYear: 2005, Languages: []string{"spa"}},
		{Key: "/works/OL3W", Title: "The Ember Gate", FirstPublishYear: 1995},
	}}
	works := AuthorWorks{
		Format: Ebook, Source: source, Languages: func(int64) []string { return []string{"en"} },
		Hardcover: fakeHardcoverAuthor{{ID: 9, Title: "The Glass Orchard", Year: 1991}, {ID: 10, Title: "A Lone Lantern", Year: 2010}},
	}
	docs, err := works.writtenBy(t.Context(), "Mara Quell", "OL2001A", authorQuery{languages: []string{"en"}})
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	for _, doc := range docs {
		titles = append(titles, doc.Title)
	}
	if want := []string{"The Glass Orchard", "The Ember Gate"}; !slices.Equal(titles, want) {
		t.Errorf("written = %v, want %v: the Spanish-only book is a translation", titles, want)
	}
	got := works.withHardcover(t.Context(), "Mara Quell", map[string]bool{}, []media.KnownFor{{Title: "The Glass Orchard", Year: 1991}})
	titles = nil
	for _, one := range got {
		titles = append(titles, one.Title)
	}
	if want := []string{"A Lone Lantern", "The Glass Orchard"}; !slices.Equal(titles, want) {
		t.Errorf("with Hardcover = %v, want %v: the listed title is not added twice", titles, want)
	}
}

type namedSearch struct{ fakeOpenLibrary }

func (namedSearch) ByAuthor(context.Context, string, int) ([]openlibrary.Doc, error) {
	return []openlibrary.Doc{
		{Key: "/works/OL1W", Title: "The Glass Orchard", AuthorNames: []string{"Other Writer", "Mara Quell"}, AuthorKeys: []string{"OL9A", "OL2001A"}},
		{Key: "/works/OL2W", Title: "The Ember Gate", AuthorNames: []string{"Mara Quell"}, AuthorKeys: []string{"OL2001A"}},
	}, nil
}

func TestAnAuthorFoundByNameLearnsTheirOpenLibraryKey(t *testing.T) {
	works := AuthorWorks{Format: Ebook, Source: &namedSearch{}}
	var learned string
	if _, err := works.writtenBy(t.Context(), "Mara Quell", "", authorQuery{learned: &learned}); err != nil {
		t.Fatal(err)
	}
	if learned != "OL2001A" {
		t.Errorf("learned key = %q, want OL2001A", learned)
	}
}
