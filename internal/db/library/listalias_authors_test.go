package library_test

import (
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
)

func TestAListedPenNameIsAnotherNameOfTheAuthorInItsOwnMediaType(t *testing.T) {
	opened, _ := newLibrary(t)
	entry := func(mediaType, alias string) library.ListAlias {
		return library.ListAlias{MediaType: mediaType, Entity: "person", Name: "Nora Vale", Alias: alias, Kind: "pen_name", Confidence: 1, Rank: library.RankShipped}
	}
	if err := library.NewListAliases(opened).Replace(t.Context(), 1, 0, []library.ListAlias{entry("book", "N. V. Harbour"), entry("music", "DJ Lantern")}); err != nil {
		t.Fatal(err)
	}
	got, err := library.NewSeriesReader(opened).AuthorAliases(t.Context(), 1, 0, "book", "author", []string{"Nora Vale"})
	if err != nil || !slices.Equal(got, []string{"N. V. Harbour"}) {
		t.Fatalf("aliases = %v, %v", got, err)
	}
}

func TestTheUsersListOutranksTheShippedOneOnAPenName(t *testing.T) {
	opened, _ := newLibrary(t)
	lists := library.NewListAliases(opened)
	entry := func(name string, builtin bool) []library.ListAlias {
		return []library.ListAlias{{MediaType: "book", Entity: "person", Name: name, Alias: "N. V. Harbour", Kind: "pen_name", Confidence: 1, Rank: rankOf(builtin)}}
	}
	if err := lists.Replace(t.Context(), 1, 0, entry("Nora Vale", true)); err != nil {
		t.Fatal(err)
	}
	if err := lists.Replace(t.Context(), 2, 0, entry("Ivo Marrow", false)); err != nil {
		t.Fatal(err)
	}
	reader := library.NewSeriesReader(opened)
	shipped, err := reader.AuthorAliases(t.Context(), 1, 0, "book", "author", []string{"Nora Vale"})
	if err != nil || len(shipped) != 0 {
		t.Fatalf("shipped aliases = %v, %v", shipped, err)
	}
	own, err := reader.AuthorAliases(t.Context(), 1, 0, "book", "author", []string{"Ivo Marrow"})
	if err != nil || !slices.Equal(own, []string{"N. V. Harbour"}) {
		t.Fatalf("own aliases = %v, %v", own, err)
	}
}
