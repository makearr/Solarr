package library_test

import (
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
)

func TestListedAliasesReachLookupsAndLeaveWithTheirList(t *testing.T) {
	opened, _ := newLibrary(t)
	series := library.NewSeries(opened)
	add := func(title, tvdb string) int64 {
		write := sampleSeries()
		write.Work.CanonicalTitle, write.Work.SortTitle = title, title
		write.IDs = []library.ExternalIDWrite{{Provider: "tvdb", ExternalID: tvdb}}
		write.Parts = []library.SeriesPartWrite{{MediaRef: "s01:e01", SortKey: "a"}}
		result, err := series.Upsert(t.Context(), seriesAt, write)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := library.NewDesired(opened).EnsureSeasonItem(t.Context(), library.SeasonRequest{WorkID: result.WorkID, MediaRef: "s01", CategoryID: 5, ProfileID: 1}); err != nil {
			t.Fatal(err)
		}
		return result.WorkID
	}
	harbour, tide := add("The Harbour", "1"), add("Tide Line", "2")

	lists := library.NewListAliases(opened)
	entry := func(entity, name, id, alias, part string) library.ListAlias {
		provider := ""
		if id != "" {
			provider = "tvdb"
		}
		return library.ListAlias{MediaType: "tv", Entity: entity, Name: name, Provider: provider, ExternalID: id, PartRef: part, Alias: alias, Kind: "alias", Confidence: 1}
	}
	if err := lists.Replace(t.Context(), 1, 0, []library.ListAlias{
		entry("work", "harbour", "", "Der Hafen", ""),
		entry("work", "", "2", "Gezeiten", ""),
		entry("work", "", "2", "Both", ""),
		entry("work", "", "1", "Both", ""),
		entry("work", "", "2", "The Harbour", ""),
		entry("part", "Harbour", "", "Ankunft", "s01:e01"),
	}); err != nil {
		t.Fatal(err)
	}
	if err := lists.Replace(t.Context(), 2, 9, []library.ListAlias{entry("work", "Harbour", "", "Elsewhere", "")}); err != nil {
		t.Fatal(err)
	}

	listed := func() map[string]int64 {
		t.Helper()
		titles, err := library.NewSeriesReader(opened).TitlesOf(t.Context(), "tv", 5)
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]int64{}
		for _, title := range titles {
			if !title.Canonical && title.Title != "Alt Name" {
				got[title.Title] = title.WorkID
			}
		}
		return got
	}
	// "Both" names two works, "The Harbour" is another work's own name, list 2 belongs to another library.
	if got := listed(); len(got) != 2 || got["Der Hafen"] != harbour || got["Gezeiten"] != tide {
		t.Fatalf("titles = %v", got)
	}
	detail, err := library.NewSeriesReader(opened).GetOf(t.Context(), "tv", 5, harbour, seriesAt)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(detail.Aliases, "Der Hafen") || slices.Contains(detail.Aliases, "Elsewhere") || !slices.Equal(detail.Episodes[0].AltTitles, []string{"Ankunft"}) {
		t.Errorf("aliases = %v, episode = %v", detail.Aliases, detail.Episodes[0].AltTitles)
	}

	if err := lists.Delete(t.Context(), 1); err != nil {
		t.Fatal(err)
	}
	after, err := library.NewSeriesReader(opened).GetOf(t.Context(), "tv", 5, harbour, seriesAt)
	if err != nil || len(listed()) != 0 || !slices.Equal(after.Aliases, []string{"Alt Name"}) {
		t.Errorf("after removing the list: %v %v %v", listed(), after.Aliases, err)
	}
}
