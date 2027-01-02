package library_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/identify/samework"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/service/duplicates"
)

type comparingType struct{}

func (comparingType) Descriptor() media.Descriptor { return media.Descriptor{Key: "movie"} }

func (comparingType) DuplicatePolicy() samework.Policy {
	return samework.Policy{CastTellsApart: true, CastSupports: true}
}

type revertible struct{ identity library.Identity }

func (r revertible) Fold(ctx context.Context, dropID, keepID int64, reason string) error {
	_, _, err := r.identity.MergeWorkRevertibly(ctx, dropID, keepID, reason)
	return err
}

// comparePass runs the pass until it asks for no further run.
func comparePass(t *testing.T, identity library.Identity) {
	t.Helper()
	registry, err := media.NewRegistry(comparingType{})
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	again := true
	service := duplicates.Service{Works: identity, Folder: revertible{identity}, Media: registry,
		Again: func(context.Context) error { again = true; return nil }}
	for runs := 0; again; runs++ {
		if runs > 20 {
			t.Fatal("the pass never settles")
		}
		again = false
		if err := service.Run(t.Context(), jobs.Job{}); err != nil {
			t.Fatalf("Run: %v", err)
		}
	}
}

// createFilm makes a work of 2001 with the people given and the id a source lists it under.
func createFilm(t *testing.T, opened *store.Store, title, externalID string, people ...int64) int64 {
	t.Helper()
	work := createWork(t, opened, "movie", title)
	run(t, opened, `UPDATE work SET year = 2001 WHERE id = ?`, work.ID)
	run(t, opened, `INSERT INTO work_external_id (provider, external_id, work_id, confidence, first_seen_at) VALUES ('source', ?, ?, 1, 1)`, externalID, work.ID)
	for order, person := range people {
		run(t, opened, `INSERT OR IGNORE INTO person (id, name, sort_name, added_at) VALUES (?, 'Invented Person ' || ?, 'x', 1)`, person, person)
		run(t, opened, `INSERT INTO credit (work_id, person_id, role, ord) VALUES (?, ?, 'actor', ?)`, work.ID, person, order)
	}
	return work.ID
}

func run(t *testing.T, opened *store.Store, statement string, arguments ...any) {
	t.Helper()
	err := opened.Write(t.Context(), store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, statement, arguments...)
		return err
	})
	if err != nil {
		t.Fatalf("%s: %v", statement, err)
	}
}

func count(t *testing.T, opened *store.Store, query string, arguments ...any) (n int64) {
	t.Helper()
	if err := opened.Read().QueryRowContext(t.Context(), query, arguments...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

const works = `SELECT COUNT(*) FROM work`

func TestDuplicatePass_FoldsAClearPairAndAnUndoStays(t *testing.T) {
	opened, _ := newLibrary(t)
	identity := library.NewIdentity(opened)
	first := createFilm(t, opened, "The Invented Harbour", "one", 1, 2)
	second := createFilm(t, opened, "The Invented Harbour", "two", 1, 2)

	comparePass(t, identity)
	if n := count(t, opened, works); n != 1 {
		t.Fatalf("%d works, want one", n)
	}
	if n := count(t, opened, `SELECT COUNT(*) FROM work_external_id WHERE work_id = ?`, first); n != 2 {
		t.Errorf("the kept work holds %d ids, want both, so neither is added again", n)
	}
	merges, err := identity.MergesInto(t.Context(), first)
	if err != nil || len(merges) != 1 || merges[0].Reason != "same work: cast" || merges[0].DroppedWorkID != second {
		t.Fatalf("MergesInto = %+v, %v", merges, err)
	}
	if _, err := identity.UnmergeWork(t.Context(), merges[0].ID); err != nil {
		t.Fatalf("UnmergeWork: %v", err)
	}
	comparePass(t, identity)
	if n := count(t, opened, works); n != 2 {
		t.Errorf("%d works after the undo, want the two to stay", n)
	}
	if listed, total, err := identity.MergeSuggestions(t.Context(), library.SuggestionFilter{MediaType: "movie"}, library.SuggestionCursor{}, 10); err != nil || total != 0 {
		t.Errorf("suggestions after the undo = %+v, %d, %v", listed, total, err)
	}
}

// A work added after the other was compared is still found.
func TestDuplicatePass_ALaterArrivalIsFound(t *testing.T) {
	opened, _ := newLibrary(t)
	identity := library.NewIdentity(opened)
	createFilm(t, opened, "The Invented Harbour", "one", 1)
	comparePass(t, identity)
	createFilm(t, opened, "The Invented Harbour", "two", 1)
	comparePass(t, identity)
	if n := count(t, opened, works); n != 1 {
		t.Errorf("%d works, want one", n)
	}
}

func TestDuplicatePass_SuggestsADoubtfulPairUntilRefused(t *testing.T) {
	opened, _ := newLibrary(t)
	identity := library.NewIdentity(opened)
	first := createFilm(t, opened, "The Invented Harbour", "one")
	second := createFilm(t, opened, "The Invented Harbour", "two")

	comparePass(t, identity)
	listed, total, err := identity.MergeSuggestions(t.Context(), library.SuggestionFilter{MediaType: "movie"}, library.SuggestionCursor{}, 10)
	if err != nil || total != 1 || len(listed) != 1 {
		t.Fatalf("MergeSuggestions = %+v, %d, %v", listed, total, err)
	}
	if got := listed[0]; got.WorkID != second || got.IntoWorkID != first || got.Version || len(got.Reasons) != 1 || got.Reasons[0] != samework.SameYear {
		t.Errorf("suggestion = %+v", got)
	}
	if err := identity.RefuseMerge(t.Context(), first, second); err != nil {
		t.Fatalf("RefuseMerge: %v", err)
	}
	for _, id := range []int64{first, second} {
		if err := identity.Recheck(t.Context(), id); err != nil {
			t.Fatalf("Recheck: %v", err)
		}
	}
	comparePass(t, identity)
	if _, total, err := identity.MergeSuggestions(t.Context(), library.SuggestionFilter{MediaType: "movie"}, library.SuggestionCursor{}, 10); err != nil || total != 0 {
		t.Errorf("after the refusal: %d suggestions, %v", total, err)
	}
}

// What was said of a work holds for the one that takes it over.
func TestDuplicatePass_ARefusalFollowsAMerge(t *testing.T) {
	opened, _ := newLibrary(t)
	identity := library.NewIdentity(opened)
	keep := createFilm(t, opened, "Invented Keep", "one")
	drop := createFilm(t, opened, "Invented Drop", "two")
	other := createFilm(t, opened, "Invented Other", "three")
	if err := identity.RefuseMerge(t.Context(), drop, other); err != nil {
		t.Fatalf("RefuseMerge: %v", err)
	}
	if _, err := identity.MergeWork(t.Context(), drop, keep); err != nil {
		t.Fatalf("MergeWork: %v", err)
	}
	if refused, err := identity.MergeRefused(t.Context(), other, keep); err != nil || !refused {
		t.Errorf("MergeRefused = %t, %v, want the refusal carried", refused, err)
	}
}

// The list reads strongest first, page by page, and a filter narrows it by reason.
func TestMergeSuggestions_StrongestFirstAndFiltered(t *testing.T) {
	opened, _ := newLibrary(t)
	identity := library.NewIdentity(opened)
	// A year apart with one of two people shared is weaker than the same year and nothing else.
	weakA := createFilm(t, opened, "The Invented Harbour", "one", 1)
	weakB := createFilm(t, opened, "The Invented Harbour", "two", 1)
	run(t, opened, `UPDATE work SET year = 2002 WHERE id = ?`, weakB)
	strongA := createFilm(t, opened, "An Invented Lighthouse", "three")
	createFilm(t, opened, "An Invented Lighthouse", "four")
	comparePass(t, identity)

	all := library.SuggestionFilter{MediaType: "movie"}
	first, total, err := identity.MergeSuggestions(t.Context(), all, library.SuggestionCursor{}, 1)
	if err != nil || total != 2 || len(first) != 1 {
		t.Fatalf("first page = %+v, %d, %v", first, total, err)
	}
	second, _, err := identity.MergeSuggestions(t.Context(), all, library.SuggestionCursor{Score: first[0].Score, WorkID: first[0].WorkID}, 1)
	if err != nil || len(second) != 1 || second[0].Score > first[0].Score || second[0].WorkID == first[0].WorkID {
		t.Fatalf("second page = %+v after %+v, %v", second, first, err)
	}
	year := all
	year.Reason = string(samework.OtherYear)
	if listed, total, err := identity.MergeSuggestions(t.Context(), year, library.SuggestionCursor{}, 10); err != nil || total != 1 || listed[0].IntoWorkID != weakA {
		t.Errorf("by reason = %+v, %d, %v; want the pair a year apart", listed, total, err)
	}
	none := all
	none.CategoryID = 99
	if _, total, err := identity.MergeSuggestions(t.Context(), none, library.SuggestionCursor{}, 10); err != nil || total != 0 {
		t.Errorf("a library with neither work: %d, %v", total, err)
	}
	mine := createDesired(t, opened, strongA, "SET", 1)
	none.CategoryID = mine.CategoryID
	if _, total, err := identity.MergeSuggestions(t.Context(), none, library.SuggestionCursor{}, 10); err != nil || total != 1 {
		t.Errorf("the library wanting one work of a pair: %d, %v", total, err)
	}
}
