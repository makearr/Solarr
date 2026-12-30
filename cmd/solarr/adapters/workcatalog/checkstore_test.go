package workcatalog_test

import (
	"testing"
	"time"

	"github.com/makearr/Solarr/cmd/solarr/adapters/adaptertest"
	"github.com/makearr/Solarr/cmd/solarr/adapters/workcatalog"
	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
)

func TestCheckStore_AnswersTheStoredResultWithoutKeptWorks(t *testing.T) {
	cache := adaptertest.NewSettings(t)
	opened := adaptertest.NewLibrary(t)
	works := library.NewWorks(opened)
	films, err := cache.CreateCategory(t.Context(), "movie", "Films", 10)
	if err != nil {
		t.Fatal(err)
	}
	store := workcatalog.CheckStore{Results: library.NewCheckResults(opened), Works: works, Settings: cache}
	if _, _, found, err := store.LoadLibraryCheck(t.Context(), films.ID); found || err != nil {
		t.Fatalf("a library never checked: found %v, err %v", found, err)
	}
	at := time.Unix(5000, 0).UTC()
	check := apiserver.LibraryCheck{Misplaced: []apiserver.MisplacedWork{{WorkID: 1, Title: "Invented"}}}
	if err := store.SaveLibraryCheck(t.Context(), films.ID, check, at); err != nil {
		t.Fatal(err)
	}
	got, gotAt, found, err := store.LoadLibraryCheck(t.Context(), films.ID)
	if err != nil || !found || gotAt != at || len(got.Misplaced) != 1 || got.Misplaced[0].Title != "Invented" {
		t.Errorf("load = %+v %v %v %v", got, gotAt, found, err)
	}
	resolved, err := library.NewIdentity(opened).ResolveWorksDetailed(t.Context(), at, []library.WorkLink{{
		Provider: "test", ExternalID: "1", Work: library.WorkIdentity{MediaType: "movie", CanonicalTitle: "Invented", SortTitle: "Invented"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	check.Misplaced[0].WorkID = resolved[0].WorkID
	if err := store.SaveLibraryCheck(t.Context(), films.ID, check, at); err != nil {
		t.Fatal(err)
	}
	if err := works.KeepWorkInPlace(t.Context(), resolved[0].WorkID, 1); err != nil {
		t.Fatal(err)
	}
	if got, _, _, err := store.LoadLibraryCheck(t.Context(), films.ID); err != nil || len(got.Misplaced) != 0 {
		t.Errorf("a kept work is still listed: %+v %v", got.Misplaced, err)
	}
}
