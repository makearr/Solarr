package library_test

import (
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
)

// One test per kind of entry the shipped list carries.

func TestAListedTitleReachesAFilmByIDAndByNameButNeverANamesake(t *testing.T) {
	for _, mediaType := range []string{"movie", "tv", "comic"} {
		t.Run(mediaType, func(t *testing.T) {
			opened, _ := newLibrary(t)
			write := sampleSeries()
			write.Work.MediaType, write.Work.CanonicalTitle, write.Work.SortTitle = mediaType, "Tide Line", "Tide Line"
			write.IDs = []library.ExternalIDWrite{{Provider: "tmdb", ExternalID: "2"}}
			write.Parts = []library.SeriesPartWrite{{MediaRef: "s01:e01", SortKey: "a"}}
			result, err := library.NewSeries(opened).Upsert(t.Context(), seriesAt, write)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := library.NewDesired(opened).EnsureSeasonItem(t.Context(), library.SeasonRequest{WorkID: result.WorkID, MediaRef: "s01", CategoryID: 5, ProfileID: 1}); err != nil {
				t.Fatal(err)
			}
			entry := func(name, provider, id, alias string) library.ListAlias {
				return library.ListAlias{MediaType: mediaType, Entity: "work", Name: name, Provider: provider, ExternalID: id, Alias: alias, Kind: "alias", Confidence: 1, Rank: library.RankShipped}
			}
			if err := library.NewListAliases(opened).Replace(t.Context(), 1, 0, []library.ListAlias{
				entry("", "tmdb", "2", "By Its Id"),
				entry("Tide Line", "tmdb", "2", "By Id And Name"),
				entry("Tide Line", "comicvine", "9", "Of Another Source"),
				entry("Tide Line", "tmdb", "3", "The Namesake"),
			}); err != nil {
				t.Fatal(err)
			}
			titles, err := library.NewSeriesReader(opened).TitlesOf(t.Context(), mediaType, 5)
			if err != nil {
				t.Fatal(err)
			}
			detail, err := library.NewSeriesReader(opened).GetOf(t.Context(), mediaType, 5, result.WorkID, seriesAt)
			if err != nil {
				t.Fatal(err)
			}
			for name, have := range map[string][]string{"titles": titleNames(titles), "aliases": detail.Aliases} {
				for _, want := range []string{"By Its Id", "By Id And Name", "Of Another Source"} {
					if !slices.Contains(have, want) {
						t.Errorf("%s miss %q: %v", name, want, have)
					}
				}
				if slices.Contains(have, "The Namesake") {
					t.Errorf("%s take a namesake's alias: %v", name, have)
				}
			}
		})
	}
}

func titleNames(titles []library.SeriesTitle) []string {
	var names []string
	for _, title := range titles {
		names = append(names, title.Title)
	}
	return names
}

func TestAListedArtistNameFindsTheArtistAndAnAuthorsDoesNot(t *testing.T) {
	opened, _ := newLibrary(t)
	people := library.NewPeople(opened)
	artist, err := people.ResolvePerson(t.Context(), seriesAt, library.PersonLink{Provider: "musicbrainz", ExternalID: "a-1", Person: library.PersonIdentity{Name: "The Lantern Keepers"}})
	if err != nil {
		t.Fatal(err)
	}
	entry := func(mediaType, alias string) library.ListAlias {
		return library.ListAlias{MediaType: mediaType, Entity: "person", Name: "The Lantern Keepers", Provider: "musicbrainz", ExternalID: "a-1", Alias: alias, Kind: "alias", Confidence: 1, Rank: library.RankShipped}
	}
	if err := library.NewListAliases(opened).Replace(t.Context(), 1, 0, []library.ListAlias{entry("music", "TLK"), entry("book", "Nora Vale")}); err != nil {
		t.Fatal(err)
	}
	resolve := func(name string) int64 {
		t.Helper()
		id, err := people.ResolveFolderArtist(t.Context(), seriesAt, "local:artist", name)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	if resolve("TLK") != artist || resolve("Nora Vale") == artist {
		t.Fatal("only a music name stands for an artist")
	}
}

func TestAListedLabelNameFindsTheLabel(t *testing.T) {
	opened, _ := newLibrary(t)
	series := library.NewSeries(opened)
	first := sampleSeries()
	added, err := series.Upsert(t.Context(), seriesAt, first)
	if err != nil {
		t.Fatal(err)
	}
	organisations := library.NewOrganisations(opened)
	set := func(name, id string) int64 {
		t.Helper()
		organisation, _, err := organisations.SetWorkOrganisation(t.Context(), seriesAt, added.WorkID, "label", "musicbrainz",
			&library.OrganisationLink{Kind: "label", Name: name, Provider: "musicbrainz:label", ExternalID: id})
		if err != nil {
			t.Fatal(err)
		}
		return organisation
	}
	known := set("Northlight Records", "label-1")
	if err := library.NewListAliases(opened).Replace(t.Context(), 1, 0, []library.ListAlias{
		{MediaType: "music", Entity: "label", Name: "Northlight Records", Alias: "Northlight", Kind: "alias", Confidence: 1, Rank: library.RankShipped},
	}); err != nil {
		t.Fatal(err)
	}
	if set("Northlight", "label-2") != known {
		t.Fatal("a listed label name made a second label")
	}
}
