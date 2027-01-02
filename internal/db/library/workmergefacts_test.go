package library_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
)

// shopRecord is one shop's entry of an invented film.
func shopRecord(id, studio, description string, genre string, credits ...library.SeriesCreditWrite) library.SeriesWrite {
	year := int64(2006)
	return library.SeriesWrite{
		Work: library.WorkIdentity{MediaType: "movie", CanonicalTitle: "The Invented Harbour", SortTitle: "invented harbour"},
		Year: &year, Description: description, IDs: []library.ExternalIDWrite{{Provider: "shop", ExternalID: id}},
		Genres: []string{genre}, GenreSource: "shop", GenreTree: "screen", Network: studio, OrganisationKind: "studio",
		Keywords: []string{genre + " keyword"}, Credits: credits, CertificationAge: -1,
		Fields: []library.SeriesFieldWrite{{Field: "code", Provider: "shop", Value: id}},
	}
}

func performer(id, name string) library.SeriesCreditWrite {
	return library.SeriesCreditWrite{Provider: "shop", ExternalID: id, Name: name, Role: "actor"}
}

func texts(t *testing.T, opened *store.Store, query string, arguments ...any) string {
	t.Helper()
	rows, err := opened.Read().QueryContext(t.Context(), query, arguments...)
	if err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var value string
		if err := rows.Scan(&value); err != nil {
			t.Fatal(err)
		}
		out = append(out, value)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return strings.Join(out, " | ")
}

// known is what is recorded of a work, as one comparable value.
func known(t *testing.T, opened *store.Store, workID int64) map[string]string {
	t.Helper()
	return map[string]string{
		"work":   texts(t, opened, `SELECT COALESCE(description, '') || ' / ' || COALESCE(runtime_ms, 0) FROM work WHERE id = ?`, workID),
		"cast":   texts(t, opened, `SELECT p.name FROM credit c JOIN person p ON p.id = c.person_id WHERE c.work_id = ? ORDER BY p.name`, workID),
		"genres": texts(t, opened, `SELECT t.name FROM tag_assignment a JOIN tag t ON t.id = a.tag_id WHERE a.subject_type = 'work' AND a.subject_id = ? ORDER BY t.name`, workID),
		"words":  texts(t, opened, `SELECT value FROM work_classification WHERE work_id = ? AND kind = 'keyword' ORDER BY value`, workID),
		"studio": texts(t, opened, `SELECT o.name FROM work_organisation w JOIN organisation o ON o.id = w.organisation_id WHERE w.work_id = ? ORDER BY o.name`, workID),
		"code":   texts(t, opened, `SELECT value FROM work_field WHERE work_id = ? AND field = 'code'`, workID),
	}
}

func TestMergeWork_UnitesWhatBothRecordsKnow(t *testing.T) {
	opened, _ := newLibrary(t)
	series := library.NewSeries(opened)
	identity := library.NewIdentity(opened)
	upsert := func(write library.SeriesWrite) int64 {
		result, err := series.Upsert(t.Context(), seriesAt, write)
		if err != nil {
			t.Fatalf("Upsert: %v", err)
		}
		return result.WorkID
	}
	first := shopRecord("a1", "Invented Pictures", "Short.", "Drama", performer("p1", "Rosalinda Vale"))
	second := shopRecord("b1", "Other House", "A much longer account of the harbour.", "Comedy",
		performer("p9", "Rosalinde Vale"), performer("p2", "Ben Birch"))
	runtime := int64(7_200_000)
	second.RuntimeMs = &runtime
	keep, drop := upsert(first), upsert(second)
	keptBefore, droppedBefore := known(t, opened, keep), known(t, opened, drop)

	_, logID, err := identity.MergeWorkRevertibly(t.Context(), drop, keep, "test")
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	united := map[string]string{
		"work":   "A much longer account of the harbour. / 7200000",
		"cast":   "Ben Birch | Rosalinda Vale",
		"genres": "Comedy | Drama",
		"words":  "Comedy keyword | Drama keyword",
		"studio": "Invented Pictures",
		"code":   "a1",
	}
	if got := known(t, opened, keep); !reflect.DeepEqual(got, united) {
		t.Errorf("merged = %v, want %v", got, united)
	}

	// Either record read again adds nothing twice and takes nothing back.
	refresh := first
	refresh.RefreshOf, refresh.Force = keep, true
	upsert(refresh)
	again := second
	again.Force = true
	if into := upsert(again); into != keep {
		t.Fatalf("the folded record made work %d, want %d", into, keep)
	}
	upsert(again)
	if got := known(t, opened, keep); !reflect.DeepEqual(got, united) {
		t.Errorf("after both records were read again = %v, want %v", got, united)
	}
	ids, err := library.NewSeriesReader(opened).ProviderIDs(t.Context(), keep)
	if err != nil || ids["shop"] != "a1" {
		t.Errorf("the work's own id = %v (%v), want a1", ids, err)
	}

	if _, err := identity.UnmergeWork(t.Context(), logID); err != nil {
		t.Fatalf("unmerge: %v", err)
	}
	if got := known(t, opened, keep); !reflect.DeepEqual(got, keptBefore) {
		t.Errorf("kept after undo = %v, want %v", got, keptBefore)
	}
	if got := known(t, opened, drop); !reflect.DeepEqual(got, droppedBefore) {
		t.Errorf("dropped after undo = %v, want %v", got, droppedBefore)
	}
}

func TestMergeWork_AHandSetValueAndTheRankedSourceWin(t *testing.T) {
	opened, _ := newLibrary(t)
	identity := library.NewIdentity(opened)
	made := func(description, provider string, place int64) int64 {
		work := createWork(t, opened, "movie", "The Invented Harbour")
		run(t, opened, `UPDATE work SET description = ? WHERE id = ?`, description, work.ID)
		run(t, opened, `INSERT INTO work_field (work_id, field, provider, value, fetched_at) VALUES (?, 'code', ?, 'x', 1)`, work.ID, provider)
		run(t, opened, `UPDATE work_field SET place = ? WHERE work_id = ?`, place, work.ID)
		return work.ID
	}
	merged := func(drop, keep int64) string {
		if _, err := identity.MergeWork(t.Context(), drop, keep); err != nil {
			t.Fatalf("merge: %v", err)
		}
		return texts(t, opened, `SELECT description FROM work WHERE id = ?`, keep)
	}
	keep := made("The longer text of a lower source.", "lower", 2)
	if got := merged(made("Ranked.", "higher", 1), keep); got != "Ranked." {
		t.Errorf("description = %q, want the higher source's", got)
	}
	keep = made("Typed by hand.", "lower", 2)
	run(t, opened, `INSERT INTO work_field (work_id, field, provider, value, fetched_at) VALUES (?, 'description', '__manual__', 'Typed by hand.', 1)`, keep)
	if got := merged(made("A far longer text of a higher source.", "higher", 1), keep); got != "Typed by hand." {
		t.Errorf("description = %q, want the hand-set one", got)
	}
}
