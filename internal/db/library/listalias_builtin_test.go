package library_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
)

func TestAListOfTheUsersOwnOutranksTheShippedOne(t *testing.T) {
	opened, _ := newLibrary(t)
	lists := library.NewListAliases(opened)
	entry := func(name, alias string, builtin bool) library.ListAlias {
		return library.ListAlias{MediaType: "comic", Entity: "work", Name: name, Alias: alias, Kind: "alias", Confidence: 1, Rank: rankOf(builtin)}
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

func rankOf(shipped bool) int {
	if shipped {
		return library.RankShipped
	}
	return library.RankListed
}

func TestEntriesTypedHereOutrankAnAddedListAndCountOnce(t *testing.T) {
	opened, _ := newLibrary(t)
	lists := library.NewListAliases(opened)
	entry := func(name string) library.ListAlias {
		return library.ListAlias{MediaType: "comic", Entity: "work", Name: name, Alias: "Harbor Lamps", Kind: "alias", Confidence: 1}
	}
	names := func() []string {
		t.Helper()
		got, err := lists.NamesFor(t.Context(), "comic", 0, "Harbor Lamps")
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if err := lists.Replace(t.Context(), 2, 0, []library.ListAlias{entry("Tide Line")}); err != nil {
		t.Fatal(err)
	}
	// Typed twice, and once as the added list has it: still one row each.
	for range 2 {
		if err := lists.SaveOwn(t.Context(), 3, 0, entry("Quiet Pier"), entry("Tide Line")); err != nil {
			t.Fatal(err)
		}
	}
	if count, err := lists.Count(t.Context(), 3); err != nil || count != 2 {
		t.Fatalf("own entries = %d, %v", count, err)
	}
	merged, err := lists.Merged(t.Context(), "harbor", "", 0, 10)
	if err != nil || len(merged) != 2 {
		t.Fatalf("merged = %+v, %v", merged, err)
	}
	both := map[string][]int64{}
	own := map[string]int64{}
	for _, row := range merged {
		slices.Sort(row.ListIDs)
		both[row.Name], own[row.Name] = row.ListIDs, row.OwnID
	}
	if !slices.Equal(both["Tide Line"], []int64{2, 3}) || !slices.Equal(both["Quiet Pier"], []int64{3}) || own["Quiet Pier"] == 0 {
		t.Fatalf("lists = %v, own = %v", both, own)
	}
	if got := names(); !slices.Equal(got, []string{"Quiet Pier", "Tide Line"}) && !slices.Equal(got, []string{"Tide Line", "Quiet Pier"}) {
		t.Fatalf("own only = %v", got)
	}
	if err := lists.DeleteOwn(t.Context(), 2, own["Quiet Pier"]); err == nil {
		t.Fatal("an entry was removed through another list")
	}
	for _, id := range own {
		if err := lists.DeleteOwn(t.Context(), 3, id); err != nil {
			t.Fatal(err)
		}
	}
	if got := names(); !slices.Equal(got, []string{"Tide Line"}) {
		t.Fatalf("after removing = %v", got)
	}
}

func TestOneNameIsOneRowWhateverItsTypesAndTypedOnesComeFirst(t *testing.T) {
	opened, _ := newLibrary(t)
	lists := library.NewListAliases(opened)
	entry := func(mediaType, id, name, alias string) library.ListAlias {
		return library.ListAlias{MediaType: mediaType, Entity: "work", Name: name, Alias: alias, Provider: "tmdb", ExternalID: id, Kind: "alias"}
	}
	if err := lists.Replace(t.Context(), 2, 0, []library.ListAlias{entry("movie", "1", "Tide Line", "Amber Reach"), entry("tv", "2", "Tide Line", "Amber Reach"), entry("movie", "3", "Cold Pier", "Bright Harbour")}); err != nil {
		t.Fatal(err)
	}
	if err := lists.SaveOwn(t.Context(), 3, 0, entry("movie", "4", "Quiet Bay", "Cedar Point")); err != nil {
		t.Fatal(err)
	}
	var got []string
	var after library.AliasRow
	// One row a page, so the cursor is walked across the change from typed to listed rows.
	for range 5 {
		page, err := lists.Rows(t.Context(), "", after, 1)
		if err != nil {
			t.Fatal(err)
		}
		if len(page) == 0 {
			break
		}
		after = page[0]
		got = append(got, fmt.Sprintf("%s %v %d", after.Alias, after.Types, len(after.OwnIDs)))
	}
	want := []string{"Cedar Point [movie] 1", "Amber Reach [movie tv] 0", "Bright Harbour [movie] 0"}
	if !slices.Equal(got, want) {
		t.Fatalf("rows = %q, want %q", got, want)
	}
}
