package library_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
)

func TestForgetID_StaysForgottenUntilTakenBack(t *testing.T) {
	opened, _ := newLibrary(t)
	people := library.NewPeople(opened)
	person := renamed(t, people, "alpha:person", "a1", "Zela Moru", "")
	wrong := library.PersonID{Provider: "beta:person", ExternalID: "b1"}
	if err := people.AddExternalID(t.Context(), person, wrong.Provider, wrong.ExternalID); err != nil {
		t.Fatal(err)
	}
	if err := people.ForgetID(t.Context(), person, wrong); err != nil {
		t.Fatal(err)
	}
	held := func() []library.PersonID {
		t.Helper()
		ids, err := people.IDs(t.Context(), person)
		if err != nil {
			t.Fatal(err)
		}
		return ids.Held
	}
	only := []library.PersonID{{Provider: "alpha:person", ExternalID: "a1"}}
	if err := people.AddExternalID(t.Context(), person, wrong.Provider, wrong.ExternalID); err != nil || !slices.Equal(held(), only) {
		t.Errorf("added again: %+v, %v", held(), err)
	}
	// The same name under the forgotten id is someone else, and the sweep does not join the two.
	other := resolveNamed(t, people, wrong.Provider, wrong.ExternalID, "Zela Moru", "")
	if other == person {
		t.Fatal("the forgotten id was linked back by name")
	}
	if merged, err := people.ConvergePeople(t.Context()); err != nil || merged != 0 {
		t.Errorf("merged %d, %v", merged, err)
	}
	ids, err := people.IDs(t.Context(), person)
	want := []library.ForgottenPersonID{{PersonID: wrong, HolderID: other, HolderName: "Zela Moru"}}
	if err != nil || !slices.Equal(ids.Forgotten, want) {
		t.Fatalf("forgotten = %+v, %v", ids.Forgotten, err)
	}
	// Taken back while someone else holds it: they keep it.
	if err := people.RestoreID(t.Context(), person, wrong); err != nil || !slices.Equal(held(), only) {
		t.Errorf("restore: %+v, %v", held(), err)
	}
	if ids, err := people.IDs(t.Context(), person); err != nil || len(ids.Forgotten) != 0 {
		t.Errorf("still forgotten: %+v, %v", ids.Forgotten, err)
	}
	if err := people.AddExternalID(t.Context(), person, "local:artist", "x"); err != nil {
		t.Fatal(err)
	}
	for _, err := range []error{
		people.RestoreID(t.Context(), person, wrong),
		people.ForgetID(t.Context(), person, wrong),
		people.ForgetID(t.Context(), person, library.PersonID{Provider: "local:artist", ExternalID: "x"}),
	} {
		if !errors.Is(err, library.ErrNoSuchPersonID) {
			t.Errorf("err = %v", err)
		}
	}
}

func TestForgetID_TakenBackReturnsTheFreeIDAndAManualMergeOverrides(t *testing.T) {
	opened, _ := newLibrary(t)
	people := library.NewPeople(opened)
	person := renamed(t, people, "alpha:person", "a1", "Zela Moru", "")
	id := library.PersonID{Provider: "alpha:person", ExternalID: "a1"}
	if err := people.ForgetID(t.Context(), person, id); err != nil {
		t.Fatal(err)
	}
	if err := people.RestoreID(t.Context(), person, id); err != nil {
		t.Fatal(err)
	}
	if ids, err := people.IDs(t.Context(), person); err != nil || !slices.Equal(ids.Held, []library.PersonID{id}) {
		t.Fatalf("held = %+v, %v", ids.Held, err)
	}
	if err := people.ForgetID(t.Context(), person, id); err != nil {
		t.Fatal(err)
	}
	other := renamed(t, people, id.Provider, id.ExternalID, "Zela Moru", "")
	if err := people.MergePeople(t.Context(), other, person); err != nil {
		t.Fatal(err)
	}
	ids, err := people.IDs(t.Context(), person)
	if err != nil || !slices.Equal(ids.Held, []library.PersonID{id}) || len(ids.Forgotten) != 0 {
		t.Errorf("after the merge: %+v, %v", ids, err)
	}
}

func TestForgetID_OfAWikidataItemIsNotBridgedBack(t *testing.T) {
	opened, _ := newLibrary(t)
	people := library.NewPeople(opened)
	person := renamed(t, people, "alpha:person", "a1", "Zela Moru", "")
	if _, err := people.LinkWikidata(t.Context(), person, "Q7"); err != nil {
		t.Fatal(err)
	}
	if err := people.ForgetID(t.Context(), person, library.PersonID{Provider: library.ProviderWikidata, ExternalID: "Q7"}); err != nil {
		t.Fatal(err)
	}
	holder := renamed(t, people, "beta:person", "b1", "Ada Vale", "")
	if _, err := people.LinkWikidata(t.Context(), holder, "Q7"); err != nil {
		t.Fatal(err)
	}
	if survivor, err := people.LinkWikidata(t.Context(), person, "Q7"); err != nil || survivor != person || !exists(t, people, person) || !exists(t, people, holder) {
		t.Errorf("bridged to %d, %v", survivor, err)
	}
}
