package book

import (
	"context"
	"log/slog"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/storetest"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/metadata/audible"
	"github.com/makearr/Solarr/internal/metadata/hardcover"
	"github.com/makearr/Solarr/internal/metadata/openlibrary"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/migrations"
)

func openFollowLibrary(t *testing.T) *store.Store {
	t.Helper()
	directory := t.TempDir()
	opened, err := storetest.Open(t, clock.NewFakeAtEpoch(), store.Config{
		Name: "library", Path: filepath.Join(directory, "library.db"), Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = opened.Close() })
	owner, err := migrations.Library()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(t.Context(), opened, directory, owner); err != nil {
		t.Fatal(err)
	}
	return opened
}

func TestFollowingAnAuthorOffersTheirBooksFromTheFollowsYearOrEveryOneWithTheBackCatalogue(t *testing.T) {
	opened := openFollowLibrary(t)
	now := clock.NewFakeAtEpoch().Now()
	author, err := library.NewPeople(opened).ResolvePerson(t.Context(), now, library.PersonLink{
		Provider: "openlibrary:author", ExternalID: "OL2001A", Person: library.PersonIdentity{Name: "Mara Quell"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := library.NewSeries(opened).Upsert(t.Context(), now, library.SeriesWrite{
		Work: library.WorkIdentity{MediaType: "book", CanonicalTitle: "The Lantern Keeper", SortTitle: "lantern keeper"},
		IDs:  []library.ExternalIDWrite{{Provider: ProviderOpenLibrary, ExternalID: "OL1001W"}},
	}); err != nil {
		t.Fatal(err)
	}
	following := Following{
		Authors: AuthorWorks{Format: Ebook, People: library.NewPeople(opened), Reader: library.NewSeriesReader(opened), Source: &fakeOpenLibrary{works: []openlibrary.Doc{
			{Key: "/works/OL1002W", Title: "The Glass Orchard", AuthorNames: []string{"Mara Quell"}, FirstPublishYear: 1991, CoverID: 7},
			{Key: "/works/OL1001W", Title: "The Lantern Keeper", AuthorNames: []string{"Mara Quell"}, FirstPublishYear: 1987},
		}}},
		Catalog: Catalog{Service: Service{Format: Ebook, Series: library.NewSeries(opened)}},
	}
	follow := media.Follow{SubjectType: "person", SubjectID: author, CategoryID: 5, BackCatalogue: true}
	got, err := following.FollowCandidates(t.Context(), follow)
	if err != nil {
		t.Fatal(err)
	}
	want := []media.FollowCandidate{
		{Provider: ProviderOpenLibrary, ExternalID: "OL1002W", Title: "The Glass Orchard", Year: 1991, PosterURL: "https://covers.openlibrary.org/b/id/7-L.jpg", Role: RoleAuthor},
		{Provider: ProviderOpenLibrary, ExternalID: "OL1001W", Title: "The Lantern Keeper", Year: 1987, Role: RoleAuthor, Held: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("back catalogue = %+v\nwant %+v", got, want)
	}

	follow.BackCatalogue, follow.CreatedAt = false, time.Date(1992, 6, 1, 0, 0, 0, 0, time.UTC).Unix()
	if got, _ := following.FollowCandidates(t.Context(), follow); len(got) != 0 {
		t.Errorf("new books of a 1992 follow = %+v, want none: both came out before", got)
	}
	follow.CreatedAt = time.Date(1991, 1, 1, 0, 0, 0, 0, time.UTC).Unix()
	if got, _ := following.FollowCandidates(t.Context(), follow); len(got) != 1 || got[0].ExternalID != "OL1002W" {
		t.Errorf("new books from 1991 = %+v, want The Glass Orchard alone", got)
	}
	follow.Roles = []string{RoleTranslator}
	if got, _ := following.FollowCandidates(t.Context(), follow); len(got) != 0 {
		t.Errorf("a translator's follow = %+v, want none: Open Library lists books by author", got)
	}
}

type fakeHardcover struct{ books []hardcover.AuthorBook }

func (f fakeHardcover) AuthorBooks(context.Context, string, int) ([]hardcover.AuthorBook, error) {
	return f.books, nil
}

// An author's follow lists what either source knows: a book only Hardcover has is offered, one both list once.
func TestFollowingAnAuthorAlsoOffersTheBooksOnlyHardcoverLists(t *testing.T) {
	opened := openFollowLibrary(t)
	now := clock.NewFakeAtEpoch().Now()
	author, err := library.NewPeople(opened).ResolvePerson(t.Context(), now, library.PersonLink{
		Provider: "openlibrary:author", ExternalID: "OL2001A", Person: library.PersonIdentity{Name: "Mara Quell"},
	})
	if err != nil {
		t.Fatal(err)
	}
	following := Following{
		Authors: AuthorWorks{Format: Ebook, People: library.NewPeople(opened), Reader: library.NewSeriesReader(opened), Source: &fakeOpenLibrary{works: []openlibrary.Doc{
			{Key: "/works/OL1001W", Title: "The Lantern Keeper", AuthorNames: []string{"Mara Quell"}, FirstPublishYear: 1987},
		}}},
		Catalog: Catalog{Service: Service{Format: Ebook, Series: library.NewSeries(opened)}},
		Hardcover: fakeHardcover{books: []hardcover.AuthorBook{
			{ID: 77, Title: "The Lantern Keeper", Year: 1987}, {ID: 78, Title: "The Brass Compass", Year: 2003},
		}},
	}
	got, err := following.FollowCandidates(t.Context(), media.Follow{SubjectType: "person", SubjectID: author, CategoryID: 5, BackCatalogue: true})
	if err != nil {
		t.Fatal(err)
	}
	want := []media.FollowCandidate{
		{Provider: ProviderHardcover, ExternalID: "78", Title: "The Brass Compass", Year: 2003, Role: RoleAuthor},
		{Provider: ProviderOpenLibrary, ExternalID: "OL1001W", Title: "The Lantern Keeper", Year: 1987, Role: RoleAuthor, Also: map[string]string{ProviderHardcover: "77"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("candidates = %+v\nwant %+v", got, want)
	}
}

type fakeAuthorListing struct{ products []audible.Product }

func (f fakeAuthorListing) AuthorProducts(context.Context, string, int) ([]audible.Product, error) {
	return f.products, nil
}

// An audiobook author's follow also offers what only Audible's store lists; an ebook library never asks it.
func TestFollowingAnAudiobookAuthorAlsoOffersTheTitlesOnlyAudibleLists(t *testing.T) {
	opened := openFollowLibrary(t)
	author, err := library.NewPeople(opened).ResolvePerson(t.Context(), clock.NewFakeAtEpoch().Now(), library.PersonLink{
		Provider: "openlibrary:author", ExternalID: "OL2001A", Person: library.PersonIdentity{Name: "Mara Quell"},
	})
	if err != nil {
		t.Fatal(err)
	}
	listing := fakeAuthorListing{products: []audible.Product{
		{ASIN: "B000000001", Title: "The Lantern Keeper", ReleaseDate: "1987-05-01"},
		{ASIN: "B000000002", Title: "The Brass Compass", ReleaseDate: "2003-02-11"},
	}}
	for _, test := range []struct {
		format Format
		want   []string
	}{{Audiobook, []string{"B000000002", "OL1001W"}}, {Ebook, []string{"OL1001W"}}} {
		format, want := test.format, test.want
		following := Following{
			Authors: AuthorWorks{Format: format, People: library.NewPeople(opened), Reader: library.NewSeriesReader(opened), Source: &fakeOpenLibrary{works: []openlibrary.Doc{
				{Key: "/works/OL1001W", Title: "The Lantern Keeper", AuthorNames: []string{"Mara Quell"}, FirstPublishYear: 1987},
			}}},
			Catalog: Catalog{Service: Service{Format: format, Series: library.NewSeries(opened)}},
			Audible: listing,
		}
		got, err := following.FollowCandidates(t.Context(), media.Follow{SubjectType: "person", SubjectID: author, CategoryID: 5, BackCatalogue: true})
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, candidate := range got {
			ids = append(ids, candidate.ExternalID)
		}
		if !reflect.DeepEqual(ids, want) {
			t.Errorf("%s: candidates = %v, want %v", format.MediaType, ids, want)
		}
	}
}
