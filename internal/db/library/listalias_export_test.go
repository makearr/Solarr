package library_test

import (
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
)

func TestOwnAliasesAreExportedFromTitlesAndAliasFields(t *testing.T) {
	opened, _ := newLibrary(t)
	result, err := library.NewSeries(opened).Upsert(t.Context(), seriesAt, sampleSeries())
	if err != nil {
		t.Fatal(err)
	}
	if err := library.NewPeople(opened).SetAliases(t.Context(), result.WorkID, "musicbrainz", []string{"Field Name", "Example Show"}, 1); err != nil {
		t.Fatal(err)
	}
	var got []string
	if err := library.NewListAliases(opened).Own(t.Context(), func(a library.ListAlias) error {
		got = append(got, a.Entity+" "+a.Name+" = "+a.Alias+" ("+a.Provider+" "+a.ExternalID+")")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// The title itself is no alias of itself.
	want := []string{"work Example Show = Alt Name (tvdb 1234)", "work Example Show = Field Name (tvdb 1234)"}
	if !slices.Equal(got, want) {
		t.Errorf("exported %q, want %q", got, want)
	}
}
