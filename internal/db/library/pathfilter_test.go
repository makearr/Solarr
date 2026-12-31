package library_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/platform/listfilter"
)

func TestCustomFilter_PathAndAiringDates(t *testing.T) {
	opened, _ := newLibrary(t)
	people := library.NewPeople(opened)
	roots := map[int64]string{1: "/media/music", 2: "/media/other"}
	personID, err := people.ResolvePerson(t.Context(), firstSeen, library.PersonLink{
		Provider: "musicbrainz:artist", ExternalID: "artist-1", Person: library.PersonIdentity{Name: "Katupoken"},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Three works: one under each root, one without a file.
	for index, at := range []struct {
		title string
		root  int
	}{{"First", 1}, {"Second", 2}, {"Third", 0}} {
		id := index + 1
		work := createWork(t, opened, "music", at.title)
		// The work without a file is another library's, whose viewer must not learn the others' paths or sizes.
		category := int64(3)
		if at.root == 0 {
			category = 4
		}
		createDesiredInCategory(t, opened, work.ID, category)
		if err := people.AddLeadCredit(t.Context(), work.ID, personID, "artist"); err != nil {
			t.Fatal(err)
		}
		if at.root == 0 {
			continue
		}
		execAll(t, opened,
			fmt.Sprintf("INSERT INTO media_object (id, size_bytes, quick_hash, kind, first_seen_at) VALUES (%d, 3145728, 'h%d', 'audio', 1)", id, id),
			fmt.Sprintf("INSERT INTO work_file (work_id, media_object_id, first_seen_at) VALUES (%d, %d, 1)", work.ID, id),
			fmt.Sprintf("INSERT INTO library_path (media_object_id, root_folder_id, rel_path, link_kind, is_primary, created_at) VALUES (%d, %d, 'Katupoken/%s/01.flac', 'original', 1, 1)", id, at.root, at.title))
	}
	works := library.NewWorks(opened)
	titles := func(where string) []string {
		conditions, err := listfilter.Parse(where, library.WorkFields)
		if err != nil {
			t.Fatal(err)
		}
		rows, err := works.List(t.Context(), library.WorkFilter{Where: conditions, RootPaths: roots}, library.WorkCursor{}, 50)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, row := range rows {
			got = append(got, row.CanonicalTitle)
		}
		slices.Sort(got)
		return got
	}
	for where, want := range map[string][]string{
		`[{"field":"path","op":"starts_with","value":"/media/music/"}]`: {"First"},
		`[{"field":"path","op":"contains","value":"katupoken/second"}]`: {"Second"},
		`[{"field":"path","op":"not_contains","value":"/media/music"}]`: {"Second", "Third"},
		`[{"field":"path","op":"contains","value":"media katupoken "}]`: nil,
		`[{"field":"path","op":"contains","value":"other Katupoken"}]`:  {"Second"},
	} {
		if got := titles(where); !slices.Equal(got, want) {
			t.Errorf("%s lists %v, want %v", where, got, want)
		}
	}

	fields := library.PersonFields([]string{"artist"})
	for where, want := range map[string]int{
		`[{"field":"path","op":"contains","value":"/media/other/"}]`: 1,
		`[{"field":"path","op":"contains","value":"/elsewhere/"}]`:   0,
		`[{"field":"size_mb","op":"ge","value":"6"}]`:                1,
		`[{"field":"size_mb","op":"gt","value":"6"}]`:                0,
	} {
		conditions, err := listfilter.Parse(where, fields)
		if err != nil {
			t.Fatal(err)
		}
		for visible, expected := range map[int64]int{3: want, 4: 0} {
			rows, err := people.List(t.Context(), library.PeopleFilter{Where: conditions, RootPaths: roots, Visible: []int64{visible}}, library.PeopleCursor{}, 10)

			if err != nil || len(rows) != expected {
				t.Errorf("%s for library %d lists %d, %v; want %d", where, visible, len(rows), err, expected)
			}
		}
	}

	facets := []library.WorkFacet{{Key: "next_airing", Source: library.FacetPartDate, Name: "next", Kind: listfilter.Date, Sortable: true}}
	now := int64(1_800_000_000) // 2027-01-15
	execAll(t, opened,
		"INSERT INTO work_part (work_id, media_ref, available_at) VALUES (1, 'a', 1800259200)",
		"INSERT INTO work_part (work_id, media_ref, available_at) VALUES (2, 'a', 1802592000)")
	for where, want := range map[string][]string{
		`[{"field":"next_airing","op":"in_next","value":"7"}]`:         {"First"},
		`[{"field":"next_airing","op":"not_in_next","value":"7"}]`:     {"Second", "Third"},
		`[{"field":"next_airing","op":"after","value":"2027-01-31"}]`:  {"Second"},
		`[{"field":"next_airing","op":"before","value":"2027-03-01"}]`: {"First", "Second"},
	} {
		conditions, err := listfilter.Parse(where, library.FacetFields(library.WorkFields, facets))
		if err != nil {
			t.Fatal(err)
		}
		rows, err := works.List(t.Context(), library.WorkFilter{Where: conditions, Facets: facets, Now: now}, library.WorkCursor{}, 50)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, row := range rows {
			got = append(got, row.CanonicalTitle)
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%s lists %v, want %v", where, got, want)
		}
	}
}
