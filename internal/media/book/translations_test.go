package book

import (
	"context"
	"database/sql"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/db/store/storetest"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/metadata/hardcover"
	"github.com/makearr/Solarr/internal/metadata/openlibrary"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/migrations"
)

type fakeEditions map[string]openlibrary.Edition

func (f fakeEditions) ByISBN(_ context.Context, isbn string) (openlibrary.Edition, error) {
	return f[isbn], nil
}

func TestATranslationIsFoldedIntoTheOriginalTheLibraryHolds(t *testing.T) {
	foldsATranslation(t, openlibrary.Edition{TranslationOf: "The Lantern Keeper"}, "")
}

func TestATranslationNamingNoTitleIsFoldedByItsPlaceInTheSeries(t *testing.T) {
	foldsATranslation(t, openlibrary.Edition{TranslatedFrom: []struct {
		Key string `json:"key"`
	}{{Key: "/languages/eng"}}}, "2")
}

func foldsATranslation(t *testing.T, edition openlibrary.Edition, position string) {
	t.Helper()
	opened := openFollowLibrary(t)
	fake := clock.NewFakeAtEpoch()
	jobStore, err := storetest.Open(t, fake, store.Config{Name: "jobs", Path: filepath.Join(t.TempDir(), "jobs.db"), Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = jobStore.Close() })
	jobsOwner, err := migrations.Jobs()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(t.Context(), jobStore, t.TempDir(), jobsOwner); err != nil {
		t.Fatal(err)
	}
	author, err := library.NewPeople(opened).ResolvePerson(t.Context(), fake.Now(), library.PersonLink{
		Provider: ProviderOpenLibraryAuthor, ExternalID: "OL2001A", Person: library.PersonIdentity{Name: "Mara Quell"},
	})
	if err != nil {
		t.Fatal(err)
	}
	series := library.NewSeries(opened)
	add := func(title, isbn string) int64 {
		var fields []library.SeriesFieldWrite
		if position != "" {
			fields = []library.SeriesFieldWrite{{Field: FieldSeriesPosition, Provider: "test", Value: position}}
		}
		t.Helper()
		result, err := series.Upsert(t.Context(), fake.Now(), library.SeriesWrite{
			Work:    library.WorkIdentity{MediaType: "book", CanonicalTitle: title, SortTitle: title},
			IDs:     []library.ExternalIDWrite{{Provider: Ebook.Provider(ProviderISBN), ExternalID: isbn}},
			Fields:  fields,
			Credits: []library.SeriesCreditWrite{{Provider: ProviderPerson, ExternalID: PersonKey("Mara Quell"), Name: "Mara Quell", Role: RoleAuthor}},
		})
		if err != nil {
			t.Fatal(err)
		}
		return result.WorkID
	}
	original, translation := add("The Lantern Keeper", "9780000000002"), add("El Guardian del Farol", "9780000000019")
	for _, workID := range []int64{original, translation} {
		if err := opened.Write(t.Context(), store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
			return librarydb.New(tx).SetWorkLeadPerson(ctx, librarydb.SetWorkLeadPersonParams{
				LeadPersonID: sql.NullInt64{Int64: author, Valid: true}, LeadPersonSortName: sql.NullString{String: "Quell, Mara", Valid: true}, ID: workID,
			})
		}); err != nil {
			t.Fatal(err)
		}
	}
	folds := TranslationFolds{
		Format: Ebook, Identity: library.NewIdentity(opened), Patience: jobs.NewPatience(jobs.NewItemRetries(jobStore), fake), Logger: slog.New(slog.DiscardHandler),
		Source: fakeEditions{"9780000000019": edition},
	}
	folded, err := folds.Run(t.Context())
	if err != nil || folded != 1 {
		t.Fatalf("Run = %d, %v, want one folded", folded, err)
	}
	if held, _ := library.NewIdentity(opened).WorkMediaType(t.Context(), translation); held != "" {
		t.Errorf("the translation (work %d) is still its own work", translation)
	}
	if kept, _ := library.NewIdentity(opened).WorkMediaType(t.Context(), original); kept != "book" {
		t.Errorf("the original (work %d) is gone", original)
	}
}

// fakeAuthorEditions answers a lookup by title or ISBN with the editions listed for that title.
type fakeAuthorEditions map[string][]hardcover.AuthorEdition

func (f fakeAuthorEditions) FindEditions(_ context.Context, isbn, title string) ([]hardcover.AuthorEdition, error) {
	if isbn != "" {
		return f["isbn:"+isbn], nil
	}
	return f[title], nil
}

func TestAWorkNoRecordExplainsIsFoldedByTheEditionsAnotherProviderLists(t *testing.T) {
	for _, one := range []struct {
		name, isbn  string
		language    string
		wantFolded  bool
		listedTitle string
	}{
		{"foreign edition title, foreign registration group", "9786150000007", "hu", true, "A Lampas Orzo"},
		{"foreign edition title, no isbn", "", "hu", true, "A Lampas Orzo"},
		{"registration group in a language the library reads", "9780000000019", "hu", false, "A Lampas Orzo"},
		{"the listed edition is in a language the library reads", "", "en", false, "A Lampas Orzo"},
		{"no language listed, a title of its own", "", "", true, "A Lampas Orzo"},
		{"no language listed, the book's own title", "", "", false, "The Lantern Keeper"},
		{"the edition is of a book with the candidate's own title", "", "hu", false, "The Lantern Keeper"},
	} {
		opened := openFollowLibrary(t)
		fake := clock.NewFakeAtEpoch()
		jobStore, err := storetest.Open(t, fake, store.Config{Name: "jobs", Path: filepath.Join(t.TempDir(), "jobs.db"), Logger: slog.New(slog.DiscardHandler)})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = jobStore.Close() })
		jobsOwner, err := migrations.Jobs()
		if err != nil {
			t.Fatal(err)
		}
		if err := store.Migrate(t.Context(), jobStore, t.TempDir(), jobsOwner); err != nil {
			t.Fatal(err)
		}
		author, err := library.NewPeople(opened).ResolvePerson(t.Context(), fake.Now(), library.PersonLink{
			Provider: ProviderOpenLibraryAuthor, ExternalID: "OL2001A", Person: library.PersonIdentity{Name: "Mara Quell"},
		})
		if err != nil {
			t.Fatal(err)
		}
		series := library.NewSeries(opened)
		add := func(title, isbn string) int64 {
			var ids []library.ExternalIDWrite
			if isbn != "" {
				ids = []library.ExternalIDWrite{{Provider: Ebook.Provider(ProviderISBN), ExternalID: isbn}}
			}
			result, err := series.Upsert(t.Context(), fake.Now(), library.SeriesWrite{
				Work:    library.WorkIdentity{MediaType: "book", CanonicalTitle: title, SortTitle: title},
				IDs:     ids,
				Credits: []library.SeriesCreditWrite{{Provider: ProviderPerson, ExternalID: PersonKey("Mara Quell"), Name: "Mara Quell", Role: RoleAuthor}},
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := opened.Write(t.Context(), store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
				return librarydb.New(tx).SetWorkLeadPerson(ctx, librarydb.SetWorkLeadPersonParams{
					LeadPersonID: sql.NullInt64{Int64: author, Valid: true}, LeadPersonSortName: sql.NullString{String: "Quell, Mara", Valid: true}, ID: result.WorkID,
				})
			}); err != nil {
				t.Fatal(err)
			}
			return result.WorkID
		}
		original, translation := add("The Lantern Keeper", "9780000000002"), add("A Lampas Orzo", one.isbn)
		folds := TranslationFolds{
			Format: Ebook, Identity: library.NewIdentity(opened), Patience: jobs.NewPatience(jobs.NewItemRetries(jobStore), fake), Logger: slog.New(slog.DiscardHandler),
			Languages: func() []string { return []string{"en"} },
			Editions: fakeAuthorEditions{
				"A Lampas Orzo":      {{BookTitle: "The Lantern Keeper", Title: one.listedTitle, Language: one.language}},
				"isbn:9786150000007": {{BookTitle: "The Lantern Keeper", Title: one.listedTitle, Language: one.language}},
			},
		}
		folded, err := folds.Run(t.Context())
		if err != nil {
			t.Fatalf("%s: %v", one.name, err)
		}
		held, _ := library.NewIdentity(opened).WorkMediaType(t.Context(), translation)
		if (folded == 1) != one.wantFolded || (held == "") != one.wantFolded {
			t.Errorf("%s: folded %d, translation still held %q; want folded %v", one.name, folded, held, one.wantFolded)
		}
		if kept, _ := library.NewIdentity(opened).WorkMediaType(t.Context(), original); kept != "book" {
			t.Errorf("%s: the original is gone", one.name)
		}
	}
}

func TestAnISBNRegistrationGroupHintsTheLanguageOfItsArea(t *testing.T) {
	for isbn, want := range map[string]string{"9786150000007": "hu", "978-0-00-000001-9": "en", "9780000000019": "en", "9783000000000": "de", "9788000000000": "cs", "9798000000000": "en", "9791000000000": "fr", "9791100000000": "ko", "9780": "", "123": ""} {
		if got := isbnLanguage(isbn); got != want {
			t.Errorf("isbnLanguage(%q) = %q, want %q", isbn, got, want)
		}
	}
}

func TestATranslationIsMatchedToItsOriginalByTheProvidersBookIDOrAFoldedTitle(t *testing.T) {
	for _, one := range []struct {
		name, heldTitle, hitTitle string
		heldHardcoverID           string
	}{
		{"by the provider's book id", "The Lantern Keeper", "The Lantern Keeper (Ember Gate, Book 1)", "4242"},
		{"by the title with a curly apostrophe", "The Keeper's Lantern", "The Keeper\u2019s Lantern", ""},
		{"by the title without its bracketed note", "The Lantern Keeper", "The Lantern Keeper (Ember Gate, Book 1)", ""},
	} {
		opened := openFollowLibrary(t)
		fake := clock.NewFakeAtEpoch()
		jobStore, err := storetest.Open(t, fake, store.Config{Name: "jobs", Path: filepath.Join(t.TempDir(), "jobs.db"), Logger: slog.New(slog.DiscardHandler)})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = jobStore.Close() })
		jobsOwner, err := migrations.Jobs()
		if err != nil {
			t.Fatal(err)
		}
		if err := store.Migrate(t.Context(), jobStore, t.TempDir(), jobsOwner); err != nil {
			t.Fatal(err)
		}
		author, err := library.NewPeople(opened).ResolvePerson(t.Context(), fake.Now(), library.PersonLink{
			Provider: ProviderOpenLibraryAuthor, ExternalID: "OL2001A", Person: library.PersonIdentity{Name: "Mara Quell"},
		})
		if err != nil {
			t.Fatal(err)
		}
		series := library.NewSeries(opened)
		add := func(title string, ids ...library.ExternalIDWrite) int64 {
			result, err := series.Upsert(t.Context(), fake.Now(), library.SeriesWrite{
				Work: library.WorkIdentity{MediaType: "book", CanonicalTitle: title, SortTitle: title}, IDs: ids,
				Credits: []library.SeriesCreditWrite{{Provider: ProviderPerson, ExternalID: PersonKey("Mara Quell"), Name: "Mara Quell", Role: RoleAuthor}},
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := opened.Write(t.Context(), store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
				return librarydb.New(tx).SetWorkLeadPerson(ctx, librarydb.SetWorkLeadPersonParams{
					LeadPersonID: sql.NullInt64{Int64: author, Valid: true}, LeadPersonSortName: sql.NullString{String: "Quell, Mara", Valid: true}, ID: result.WorkID,
				})
			}); err != nil {
				t.Fatal(err)
			}
			return result.WorkID
		}
		var heldIDs []library.ExternalIDWrite
		if one.heldHardcoverID != "" {
			heldIDs = []library.ExternalIDWrite{{Provider: Ebook.Provider(ProviderHardcover), ExternalID: one.heldHardcoverID}}
		}
		original, translation := add(one.heldTitle, heldIDs...), add("A Lampas Orzo")
		folds := TranslationFolds{
			Format: Ebook, Identity: library.NewIdentity(opened), Patience: jobs.NewPatience(jobs.NewItemRetries(jobStore), fake), Logger: slog.New(slog.DiscardHandler),
			Languages: func() []string { return []string{"en"} },
			Editions:  fakeAuthorEditions{"A Lampas Orzo": {{BookID: 4242, BookTitle: one.hitTitle, Title: "A Lampas Orzo", Language: "hu"}}},
		}
		folded, err := folds.Run(t.Context())
		if err != nil || folded != 1 {
			t.Fatalf("%s: Run = %d, %v; want one fold", one.name, folded, err)
		}
		if held, _ := library.NewIdentity(opened).WorkMediaType(t.Context(), translation); held != "" {
			t.Errorf("%s: the translation (work %d) is still its own work", one.name, translation)
		}
		if kept, _ := library.NewIdentity(opened).WorkMediaType(t.Context(), original); kept != "book" {
			t.Errorf("%s: the original is gone", one.name)
		}
	}
}
