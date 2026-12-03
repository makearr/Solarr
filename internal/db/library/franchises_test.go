package library_test

import (
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
)

// One collection, or those of one work, are read alone, with the same rows InCategory lists for them.
func TestFranchises_OneAndOfWorkAnswerWhatInCategoryListsForThem(t *testing.T) {
	opened, _ := newLibrary(t)
	franchises := library.NewFranchises(opened)
	first, err := franchises.Create(t.Context(), "movie", 1, "First")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := franchises.Create(t.Context(), "movie", 1, "Second"); err != nil {
		t.Fatal(err)
	}
	all, err := franchises.InCategory(t.Context(), "movie", 1)
	if err != nil || len(all) != 2 {
		t.Fatalf("InCategory = %+v, %v", all, err)
	}
	one, found, err := franchises.One(t.Context(), "movie", 1, first)
	if err != nil || !found || one.ID != first || one.Name != "First" {
		t.Errorf("One = %+v, %v, %v; want the first collection", one, found, err)
	}
	if _, found, _ := franchises.One(t.Context(), "movie", 2, first); found {
		t.Error("a library listed a collection it does not hold")
	}
	if none, err := franchises.OfWork(t.Context(), "movie", 1, 999); err != nil || len(none) != 0 {
		t.Errorf("OfWork of a work in no collection = %+v, %v", none, err)
	}
}
