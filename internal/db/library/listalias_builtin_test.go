package library_test

import (
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
)

func TestAListOfTheUsersOwnOutranksTheShippedOne(t *testing.T) {
	opened, _ := newLibrary(t)
	lists := library.NewListAliases(opened)
	entry := func(name, alias string, builtin bool) library.ListAlias {
		return library.ListAlias{MediaType: "comic", Entity: "work", Name: name, Alias: alias, Kind: "alias", Confidence: 1, Builtin: builtin}
	}
	names := func() []string {
		t.Helper()
		got, err := lists.NamesFor(t.Context(), "comic", 0, "Harbor Lamps")
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if err := lists.Replace(t.Context(), 1, 0, []library.ListAlias{entry("Harbour Lights", "Harbor Lamps", true)}); err != nil {
		t.Fatal(err)
	}
	if got := names(); !slices.Equal(got, []string{"Harbour Lights"}) {
		t.Fatalf("shipped alone = %v", got)
	}
	if err := lists.Replace(t.Context(), 2, 0, []library.ListAlias{entry("Tide Line", "Harbor Lamps", false)}); err != nil {
		t.Fatal(err)
	}
	if got := names(); !slices.Equal(got, []string{"Tide Line"}) {
		t.Fatalf("with the user's = %v", got)
	}
}

func TestAStudioIsKnownByAListedNameButNeverByItsImprint(t *testing.T) {
	opened, _ := newLibrary(t)
	series := library.NewSeries(opened)
	write := sampleSeries()
	write.Network, write.OrganisationKind = "Northlight Pictures", "studio"
	if _, err := series.Upsert(t.Context(), seriesAt, write); err != nil {
		t.Fatal(err)
	}
	entry := func(alias, kind string) library.ListAlias {
		return library.ListAlias{MediaType: "adult", Entity: "studio", Name: "Northlight Pictures", Alias: alias, Kind: kind, Confidence: 1}
	}
	if err := library.NewListAliases(opened).Replace(t.Context(), 1, 0, []library.ListAlias{entry("Northlight", "alias"), entry("Lantern Room", library.ListedImprint)}); err != nil {
		t.Fatal(err)
	}
	reader := library.NewSeriesReader(opened)
	for alias, want := range map[string]string{"Northlight": "Northlight Pictures", "Lantern Room": ""} {
		got, err := reader.StudioAlsoKnownAs(t.Context(), alias)
		if err != nil || got != want {
			t.Errorf("%s = %q, %v; want %q", alias, got, err, want)
		}
	}
}
