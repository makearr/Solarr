package library_test

import (
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/platform/listfilter"
)

func TestComposer_AWorkListsSortsAndFiltersByWhoComposedMostOfIt(t *testing.T) {
	opened, _ := newLibrary(t)
	people, works, credits := library.NewPeople(opened), library.NewWorks(opened), library.NewRecordingCredits(opened)
	ctx := t.Context()
	artist := resolvePersonNamed(t, people, "orchestra", "Invented Orchestra")
	composed := func(recording, id, name, sortName string) library.RecordingCredit {
		return library.RecordingCredit{Recording: recording, Role: "composer", Name: name, ArtistID: id, SortName: sortName}
	}
	titled := map[string]int64{}
	for title, written := range map[string][]library.RecordingCredit{
		// Two of three tracks are by the composer sorted under B, however the one-track composer is called.
		"Mixed": {composed("r1", "c-b", "Ada Brook", "Brook, Ada"), composed("r2", "c-b", "Ada Brook", "Brook, Ada"), composed("r3", "c-a", "Zed Abel", "Abel, Zed")},
		"Late":  {composed("r1", "c-y", "Ann Young", "Young, Ann")},
		"Early": {composed("r1", "c-a", "Zed Abel", "Abel, Zed")},
		"None":  nil,
	} {
		work := createWork(t, opened, "music", title)
		titled[title] = work.ID
		if err := people.AddLeadCredit(ctx, work.ID, artist, "artist"); err != nil {
			t.Fatal(err)
		}
		if err := credits.Answer(ctx, library.CreditsToAsk{WorkID: work.ID, ReleaseID: "rel-" + title}, written, nil); err != nil {
			t.Fatal(err)
		}
	}
	facet := library.WorkFacet{Key: "composer", Source: library.FacetRecordingCredit, Name: "composer", Kind: listfilter.Text, Sortable: true}
	titles := func(filter library.WorkFilter) []string {
		t.Helper()
		filter.MediaType = "music"
		rows, err := works.List(ctx, filter, library.WorkCursor{}, 50)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, row := range rows {
			got = append(got, row.CanonicalTitle)
		}
		return got
	}

	sorted := titles(library.WorkFilter{Sort: library.WorkSortFacet, SortFacet: facet})
	if want := []string{"None", "Early", "Mixed", "Late"}; !reflect.DeepEqual(sorted, want) {
		t.Errorf("by composer = %v, want %v", sorted, want)
	}
	found := titles(library.WorkFilter{Facets: []library.WorkFacet{facet}, Where: []listfilter.Condition{{Field: "composer", Op: "contains", Value: "Abel"}}, Sort: library.WorkSortTitle})
	if want := []string{"Early", "Mixed"}; !reflect.DeepEqual(found, want) {
		t.Errorf("composed by Abel = %v, want %v", found, want)
	}
	values, err := works.FacetValues(ctx, []library.WorkFacet{facet}, []int64{titled["Mixed"], titled["None"]})
	if err != nil {
		t.Fatal(err)
	}
	if want := map[int64]map[string][]string{titled["Mixed"]: {"composer": {"Ada Brook", "Zed Abel"}}}; !reflect.DeepEqual(values, want) {
		t.Errorf("values = %v, want %v", values, want)
	}
	discography, err := people.Discography(ctx, artist, "artist")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][2]string{}
	for _, row := range discography {
		got[row.CanonicalTitle] = [2]string{row.Composer, row.ComposerSort}
	}
	want := map[string][2]string{"Mixed": {"Ada Brook", "Brook, Ada"}, "Late": {"Ann Young", "Young, Ann"}, "Early": {"Zed Abel", "Abel, Zed"}, "None": {"", ""}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("discography = %v, want %v", got, want)
	}
}
