package library_test

import (
	"errors"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
)

func creditedSeries() library.SeriesWrite {
	write := sampleSeries()
	write.Keywords = []string{"heist"}
	write.MoreNetworks = []library.SeriesNetworkWrite{{Name: "Other Net", Country: "US", Provider: "tmdb", ExternalID: "9", LogoURL: "https://example.test/n.png"}}
	write.Credits = []library.SeriesCreditWrite{
		{Provider: "tmdb", ExternalID: "11", Name: "A Person", ImageURL: "https://example.test/a.jpg", Role: "actor", Character: "A Role", Ord: 0},
		{Provider: "tmdb", ExternalID: "12", Name: "B Person", Role: "creator"},
		{Provider: "tmdb", ExternalID: "21", Name: "G Star", Role: "guest_star", Character: "A Guest", Ord: 500, PartRef: "s01e01"},
		{Provider: "tmdb", ExternalID: "22", Name: "Lost Episode", Role: "director", PartRef: "s09e09"},
	}
	return write
}

func TestSeriesCreditsAreStoredOnTheWorkAndOnTheirEpisode(t *testing.T) {
	opened, _ := newLibrary(t)
	series := library.NewSeries(opened)
	result, err := series.Upsert(t.Context(), seriesAt, creditedSeries())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := series.Upsert(t.Context(), seriesAt, creditedSeries()); err != nil {
		t.Fatal(err)
	}

	var credits, scoped, people int
	if err := opened.Read().QueryRowContext(t.Context(),
		`SELECT COUNT(*), COALESCE(SUM(part_id != 0), 0) FROM credit WHERE work_id = ?`, result.WorkID).Scan(&credits, &scoped); err != nil {
		t.Fatal(err)
	}
	if credits != 3 || scoped != 1 {
		t.Errorf("credits = %d, scoped = %d; want 3 (the unknown episode's skipped, a refresh adds nothing twice) and 1", credits, scoped)
	}
	var partOf int64
	if err := opened.Read().QueryRowContext(t.Context(), `SELECT part_id FROM credit WHERE role = 'guest_star'`).Scan(&partOf); err != nil {
		t.Fatal(err)
	}
	if partOf != result.PartIDs["s01e01"] {
		t.Errorf("guest star on part %d, want %d", partOf, result.PartIDs["s01e01"])
	}
	if err := opened.Read().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM person`).Scan(&people); err != nil || people != 3 {
		t.Errorf("people = %d, err = %v; want 3", people, err)
	}
	var image string
	if err := opened.Read().QueryRowContext(t.Context(),
		`SELECT json_extract(p.fields_json, '$.image_url') FROM person p JOIN person_external_id e ON e.person_id = p.id WHERE e.external_id = '11'`).Scan(&image); err != nil || image != "https://example.test/a.jpg" {
		t.Errorf("image = %q, err = %v", image, err)
	}
}

func TestSeriesNetworksKeywordsAndLogoAreStored(t *testing.T) {
	opened, _ := newLibrary(t)
	result, err := library.NewSeries(opened).Upsert(t.Context(), seriesAt, creditedSeries())
	if err != nil {
		t.Fatal(err)
	}
	var networks int
	var logo string
	if err := opened.Read().QueryRowContext(t.Context(),
		`SELECT COUNT(*) FROM work_organisation WHERE work_id = ? AND role = 'network'`, result.WorkID).Scan(&networks); err != nil || networks != 2 {
		t.Errorf("networks = %d, err = %v; want the primary and the other", networks, err)
	}
	if err := opened.Read().QueryRowContext(t.Context(),
		`SELECT json_extract(fields_json, '$.logo') FROM organisation WHERE name = 'Other Net'`).Scan(&logo); err != nil || logo != "https://example.test/n.png" {
		t.Errorf("logo = %q, err = %v", logo, err)
	}
	var keyword string
	if err := opened.Read().QueryRowContext(t.Context(),
		`SELECT value FROM work_classification WHERE work_id = ? AND kind = 'keyword'`, result.WorkID).Scan(&keyword); err != nil || keyword != "heist" {
		t.Errorf("keyword = %q, err = %v", keyword, err)
	}
}

func TestAWorksBadgeIsTheLogoOfItsOrganisationInTheBadgeFacetsRole(t *testing.T) {
	opened, _ := newLibrary(t)
	series := library.NewSeries(opened)
	withLogo := sampleSeries()
	withLogo.MoreNetworks = []library.SeriesNetworkWrite{{Name: "Example Net", Country: "US", Provider: "tmdb", ExternalID: "8", LogoURL: "https://example.test/e.png"}}
	marked, err := series.Upsert(t.Context(), seriesAt, withLogo)
	if err != nil {
		t.Fatal(err)
	}
	plain := sampleSeries()
	plain.Work.CanonicalTitle, plain.Network = "Plain Show", "Logoless Net"
	plain.IDs = []library.ExternalIDWrite{{Provider: "tvdb", ExternalID: "999"}}
	unmarked, err := series.Upsert(t.Context(), seriesAt, plain)
	if err != nil {
		t.Fatal(err)
	}
	works := library.NewWorks(opened)
	network := library.WorkFacet{Key: "network", Source: library.FacetOrganisation, Name: "network", Badge: true}
	got, err := works.Badges(t.Context(), []library.WorkFacet{network}, []int64{marked.WorkID, unmarked.WorkID})
	if err != nil {
		t.Fatal(err)
	}
	if want := map[int64]library.Badge{marked.WorkID: {Name: "Example Net", Logo: "https://example.test/e.png"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("badges = %+v, want %+v", got, want)
	}
	network.Badge = false
	if got, _ := works.Badges(t.Context(), []library.WorkFacet{network}, []int64{marked.WorkID}); len(got) != 0 {
		t.Errorf("badges without a badge facet = %+v, want none", got)
	}
}

func TestASeriesIsInTheCategoryThatWantsItAndNoOther(t *testing.T) {
	opened, _ := newLibrary(t)
	result, err := library.NewSeries(opened).Upsert(t.Context(), seriesAt, sampleSeries())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := library.NewDesired(opened).EnsureSeasonItem(t.Context(), library.SeasonRequest{WorkID: result.WorkID, MediaRef: "s01", SortKey: "s01", CategoryID: 1, ProfileID: 1, Monitored: true}); err != nil {
		t.Fatal(err)
	}
	reader := library.NewSeriesReader(opened)
	if _, err := reader.GetOf(t.Context(), "tv", 1, result.WorkID, time.Unix(1, 0)); err != nil {
		t.Errorf("GetOf(its library) = %v, want nil", err)
	}
	if _, err := reader.GetOf(t.Context(), "tv", 2, result.WorkID, time.Unix(1, 0)); !errors.Is(err, library.ErrSeriesNotFound) {
		t.Errorf("GetOf(another library) = %v, want ErrSeriesNotFound", err)
	}
}

func TestAWriteOfKnownGenresOnlyMakesNoTagOfAKeyword(t *testing.T) {
	opened, _ := newLibrary(t)
	series := library.NewSeries(opened)
	first := sampleSeries()
	first.Genres, first.GenreTree = []string{"Fantasy"}, "books"
	if _, err := series.Upsert(t.Context(), seriesAt, first); err != nil {
		t.Fatal(err)
	}
	second := sampleSeries()
	second.Work.CanonicalTitle, second.IDs = "Another", []library.ExternalIDWrite{{Provider: "tvdb", ExternalID: "777"}}
	second.Genres, second.GenreTree, second.KnownGenresOnly = []string{"Fantasy", "Rats", "Translations into Dutch"}, "books", true
	if _, err := series.Upsert(t.Context(), seriesAt, second); err != nil {
		t.Fatal(err)
	}
	tree, err := library.NewPeople(opened).TagTree(t.Context(), "books")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, node := range tree {
		names = append(names, node.Name+":"+strconv.FormatInt(node.Works, 10))
	}
	if want := []string{"Fantasy:2"}; !reflect.DeepEqual(names, want) {
		t.Errorf("tags = %v, want %v: both works are Fantasy, and no keyword became a tag", names, want)
	}
}

func TestACreditsFurtherIDIsLinkedOnceAndNeverTakenFromAnotherPerson(t *testing.T) {
	opened, _ := newLibrary(t)
	series := library.NewSeries(opened)
	write := sampleSeries()
	write.Credits = []library.SeriesCreditWrite{
		{Provider: "book:person", ExternalID: "mara quell", Name: "Mara Quell", Role: "author",
			ExternalIDs: []library.ExternalIDWrite{{Provider: "openlibrary:author", ExternalID: "OL2001A"}}},
		{Provider: "book:person", ExternalID: "m quell", Name: "M. Quell", Role: "author", Ord: 1,
			ExternalIDs: []library.ExternalIDWrite{{Provider: "openlibrary:author", ExternalID: "OL2001A"}}},
	}
	if _, err := series.Upsert(t.Context(), seriesAt, write); err != nil {
		t.Fatal(err)
	}
	people := library.NewPeople(opened)
	first, _, err := people.FindByExternalID(t.Context(), "book:person", "mara quell")
	if err != nil {
		t.Fatal(err)
	}
	holder, found, err := people.FindByExternalID(t.Context(), "openlibrary:author", "OL2001A")
	if err != nil || !found || holder != first {
		t.Errorf("OL2001A held by %d (found %v, err %v), want the first credited, %d", holder, found, err, first)
	}
}
