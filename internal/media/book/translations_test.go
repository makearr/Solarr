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
	"github.com/makearr/Solarr/internal/jobs"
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
	jobStore, err := store.Open(t.Context(), fake, store.Config{Name: "jobs", Path: filepath.Join(t.TempDir(), "jobs.db"), Logger: slog.New(slog.DiscardHandler)})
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
