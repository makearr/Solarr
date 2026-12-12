package knownfor

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/metadata/tmdb"
)

// A person's page asks the library's whole series list every time; with a library of thousands the warm answer
// has to stay well under the 200 ms a page waits for.
func TestKnownFor_WarmAnswerOnALargeLibraryStaysUnderTheBudget(t *testing.T) {
	const libraryWorks, credits = 9000, 100
	opened := openLibrary(t)
	err := opened.Write(t.Context(), store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		for i := 0; i < libraryWorks; i++ {
			result, err := tx.ExecContext(ctx, `INSERT INTO work (media_type, canonical_title, sort_title, year, added_at, updated_at) VALUES ('tv', ?, ?, ?, 0, 0)`,
				fmt.Sprintf("Held Series Number %d", i), fmt.Sprintf("held series number %d", i), 1990+i%30)
			if err != nil {
				return err
			}
			id, _ := result.LastInsertId()
			if _, err := tx.ExecContext(ctx, `INSERT INTO desired_item (work_id, category_id, profile_id, state) VALUES (?, 2, 1, 'COMPLETE')`, id); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO work_title (work_id, title, normalized, kind) VALUES (?, ?, ?, 'alias')`, id, fmt.Sprintf("Alias %d", i), fmt.Sprintf("alias %d", i)); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO work_external_id (provider, external_id, work_id, first_seen_at) VALUES ('tmdb', ?, ?, 0)`, fmt.Sprint(100000+i), id); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var remote tmdb.Person
	for i := 0; i < credits; i++ {
		credit := tmdb.Credit{ID: int64(100000 + i*70), MediaType: "tv", Name: fmt.Sprintf("Held Series Number %d", i*70), FirstAirDate: "2001-01-01"}
		if i%3 == 0 {
			credit = tmdb.Credit{ID: int64(900000 + i), MediaType: "movie", Title: fmt.Sprintf("Film %d", i), ReleaseDate: "2005-05-05"}
		}
		remote.CombinedCredits.Cast = append(remote.CombinedCredits.Cast, credit)
	}
	profiling := Profiling{People: library.NewPeople(opened), Reader: library.NewSeriesReader(opened)}
	personID, err := profiling.People.ResolvePerson(t.Context(), time.Unix(0, 0), library.PersonLink{Provider: tmdb.KeyPerson, ExternalID: "1", Person: library.PersonIdentity{Name: "Invented Person"}})
	if err != nil {
		t.Fatal(err)
	}
	profiling.knownFor(t.Context(), personID, 2, remote)
	started := time.Now()
	got := profiling.knownFor(t.Context(), personID, 2, remote)
	elapsed := time.Since(started)
	t.Logf("warm knownFor over %d library series and %d credits: %v, %d titles", libraryWorks, credits, elapsed, len(got))
	if elapsed > 400*time.Millisecond {
		t.Errorf("warm knownFor took %v, want well under 200 ms (400 ms allowed for a loaded machine)", elapsed)
	}
}

func TestKeep_FillsWhatIsEmptyAndLeavesTheRest(t *testing.T) {
	opened := openLibrary(t)
	profiling := Profiling{People: library.NewPeople(opened)}
	personID, err := profiling.People.ResolvePerson(t.Context(), time.Unix(0, 0), library.PersonLink{Provider: tmdb.KeyPerson, ExternalID: "7", Person: library.PersonIdentity{Name: "Invented Person"}})
	if err != nil {
		t.Fatal(err)
	}
	profiling.keep(t.Context(), personID, tmdb.Person{Birthday: "1970-01-02", Biography: "First text."})
	profiling.keep(t.Context(), personID, tmdb.Person{Birthday: "1999-09-09", Deathday: "2020-02-02", Biography: "Second text."})
	person, err := profiling.People.Person(t.Context(), personID)
	if err != nil {
		t.Fatal(err)
	}
	if person.Born.String != "1970-01-02" || person.Died.String != "2020-02-02" || !hasBiography(person.FieldsJson.String) || strings.Contains(person.FieldsJson.String, "Second") {
		t.Errorf("person = born %q died %q fields %q, want the first birthday, the later death date and the first biography", person.Born.String, person.Died.String, person.FieldsJson.String)
	}
	if hasBiography("") || hasBiography(`{"image_url":"x"}`) || !hasBiography(`{"biography":"x"}`) {
		t.Error("hasBiography misreads the fields")
	}
}
