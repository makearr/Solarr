package library_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strconv"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

var musicTree = []library.GenreTreeTag{
	{Name: "Rock", Children: []library.GenreTreeTag{{Name: "Metal"}}},
	{Name: "Hip Hop", Aliases: []string{"rap", "hip hop music"}},
}

// tagPaths renders a genre tree's tree as "Parent/Child" paths with their work counts, sorted.
func tagPaths(t *testing.T, people library.People, genreTree string) []string {
	t.Helper()
	tree, err := people.TagTree(t.Context(), genreTree)
	if err != nil {
		t.Fatalf("TagTree: %v", err)
	}
	byID := map[int64]library.TagNode{}
	for _, node := range tree {
		byID[node.ID] = node
	}
	var paths []string
	for _, node := range tree {
		path := node.Name
		for parent := node.ParentID; parent != 0; parent = byID[parent].ParentID {
			path = byID[parent].Name + "/" + path
		}
		paths = append(paths, path+" "+strconv.FormatInt(node.Works, 10))
	}
	slices.Sort(paths)
	return paths
}

// The shipped tree takes over a provider's tag of the same name, places the rest by the genre their name ends with
// and is applied once per version.
func TestSeedGenreTree_PlacesProviderGenresUnderTheShippedTree(t *testing.T) {
	opened, _ := newLibrary(t)
	people := library.NewPeople(opened)
	work := createWork(t, opened, "music", "Alpha")
	if err := people.AssignGenres(t.Context(), work.ID, "music", []library.GenreLink{
		{Name: "rock"}, {Name: "alternative metal"}, {Name: "polka"}, {Name: "hip hop music"},
	}); err != nil {
		t.Fatalf("AssignGenres: %v", err)
	}

	if err := people.SeedGenreTree(t.Context(), "music", 1, musicTree); err != nil {
		t.Fatalf("SeedGenreTree: %v", err)
	}
	want := []string{"Hip Hop 1", "Polka 1", "Rock 1", "Rock/Metal 0", "Rock/Metal/Alternative Metal 1"}
	if got := tagPaths(t, people, "music"); !reflect.DeepEqual(got, want) {
		t.Fatalf("tree = %v\nwant %v", got, want)
	}

	if err := people.SeedGenreTree(t.Context(), "music", 1, []library.GenreTreeTag{{Name: "Polka"}}); err != nil {
		t.Fatalf("SeedGenreTree again: %v", err)
	}
	if got := tagPaths(t, people, "music"); !reflect.DeepEqual(got, want) {
		t.Fatalf("the same version applied twice: tree = %v", got)
	}

	if err := people.AssignGenres(t.Context(), work.ID, "music", []library.GenreLink{{Name: "Rap"}, {Name: "gangsta rap"}}); err != nil {
		t.Fatalf("AssignGenres: %v", err)
	}
	want = []string{"Hip Hop 1", "Hip Hop/Gangsta Rap 1", "Polka 1", "Rock 1", "Rock/Metal 0", "Rock/Metal/Alternative Metal 1"}
	if got := tagPaths(t, people, "music"); !reflect.DeepEqual(got, want) {
		t.Fatalf("after an alias and a genre ending with one: tree = %v\nwant %v", got, want)
	}
}

// A provider's genre renamed keeps its old name as an alias; a move refuses another genre tree and its own subtree; a
// merge carries works and the merged name; a delete moves the children up.
func TestTagTree_EditMergeDelete(t *testing.T) {
	opened, _ := newLibrary(t)
	people := library.NewPeople(opened)
	if err := people.SeedGenreTree(t.Context(), "music", 1, musicTree); err != nil {
		t.Fatalf("SeedGenreTree: %v", err)
	}
	work := createWork(t, opened, "music", "Alpha")
	if err := people.AssignGenres(t.Context(), work.ID, "music", []library.GenreLink{{Name: "thrash"}}); err != nil {
		t.Fatalf("AssignGenres: %v", err)
	}
	ids := tagIDs(t, people)

	if err := people.EditTag(t.Context(), ids["Thrash"], "Thrash Metal", ids["Metal"]); err != nil {
		t.Fatalf("EditTag: %v", err)
	}
	if err := people.AssignGenres(t.Context(), work.ID, "music", []library.GenreLink{{Name: "thrash"}}); err != nil {
		t.Fatalf("AssignGenres: %v", err)
	}
	want := []string{"Hip Hop 0", "Rock 0", "Rock/Metal 0", "Rock/Metal/Thrash Metal 1"}
	if got := tagPaths(t, people, "music"); !reflect.DeepEqual(got, want) {
		t.Fatalf("after renaming a genre the provider names again: tree = %v\nwant %v", got, want)
	}

	free, err := people.CreateTag(t.Context(), "Road trip", "", 0)
	if err != nil {
		t.Fatalf("CreateTag: %v", err)
	}
	for name, move := range map[string]func() error{
		"under another genre tree": func() error { return people.EditTag(t.Context(), ids["Rock"], "Rock", free) },
		"under its own descendant": func() error { return people.EditTag(t.Context(), ids["Rock"], "Rock", ids["Metal"]) },
		"into its own descendant":  func() error { return people.MergeTag(t.Context(), ids["Rock"], ids["Metal"]) },
	} {
		if err := move(); !errors.Is(err, library.ErrTagMove) {
			t.Errorf("%s: %v, want ErrTagMove", name, err)
		}
	}
	if _, err := people.CreateTag(t.Context(), "road  TRIP", "", 0); !errors.Is(err, library.ErrTagExists) {
		t.Errorf("a second Road trip: %v, want ErrTagExists", err)
	}

	if err := people.MergeTag(t.Context(), ids["Metal"], ids["Hip Hop"]); err != nil {
		t.Fatalf("MergeTag: %v", err)
	}
	// SEC-17: what a merge left behind finds the tag it became by name; a tag that still exists is not one.
	if into, name, found, err := people.MergedInto(t.Context(), ids["Metal"], "Metal"); err != nil || !found || into != ids["Hip Hop"] || name != "Hip Hop" {
		t.Errorf("MergedInto(merged away) = %d %q %v, %v; want Hip Hop", into, name, found, err)
	}
	if _, _, found, err := people.MergedInto(t.Context(), ids["Hip Hop"], "Hip Hop"); err != nil || found {
		t.Errorf("MergedInto(existing tag) found = %v, %v; want false", found, err)
	}
	want = []string{"Hip Hop 0", "Hip Hop/Thrash Metal 1", "Rock 0"}
	if got := tagPaths(t, people, "music"); !reflect.DeepEqual(got, want) {
		t.Fatalf("after merging Metal into Hip Hop: tree = %v\nwant %v", got, want)
	}
	if err := people.AssignGenres(t.Context(), work.ID, "music", []library.GenreLink{{Name: "metal"}}); err != nil {
		t.Fatalf("AssignGenres: %v", err)
	}
	if got := tagPaths(t, people, "music"); !slices.Contains(got, "Hip Hop 1") {
		t.Fatalf("the merged name lands on the kept tag: tree = %v", got)
	}

	if err := people.DeleteTag(t.Context(), ids["Hip Hop"]); err != nil {
		t.Fatalf("DeleteTag: %v", err)
	}
	if got, want := tagPaths(t, people, "music"), []string{"Rock 0", "Thrash Metal 1"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("after deleting Hip Hop: tree = %v, want %v", got, want)
	}
}

func tagIDs(t *testing.T, people library.People) map[string]int64 {
	t.Helper()
	tree, err := people.TagTree(t.Context(), "*")
	if err != nil {
		t.Fatalf("TagTree: %v", err)
	}
	ids := map[string]int64{}
	for _, node := range tree {
		ids[node.Name] = node.ID
	}
	return ids
}

// Genres stored before they were tags move into the work's type's genre tree, aliases splitting a combined one.
func TestConvertClassificationGenres_MovesThemIntoTheGenreTree(t *testing.T) {
	opened, _ := newLibrary(t)
	people := library.NewPeople(opened)
	if err := people.SeedGenreTree(t.Context(), "screen", 1, []library.GenreTreeTag{
		{Name: "Action", Aliases: []string{"Action & Adventure"}}, {Name: "Adventure", Aliases: []string{"Action & Adventure"}},
	}); err != nil {
		t.Fatalf("SeedGenreTree: %v", err)
	}
	series := createWork(t, opened, "tv", "Show")
	write(t, opened, func(ctx context.Context, q *librarydb.Queries) error {
		for _, genre := range []string{"Action & Adventure", "Drama"} {
			if err := q.SetWorkClassification(ctx, librarydb.SetWorkClassificationParams{WorkID: series.ID, Kind: "genre", Value: genre, Source: "tmdb"}); err != nil {
				return err
			}
		}
		return nil
	})

	converted, err := people.ConvertClassificationGenres(t.Context(), func(mediaType string) string {
		return map[string]string{"tv": "screen"}[mediaType]
	})
	if err != nil || converted != 1 {
		t.Fatalf("ConvertClassificationGenres = %d, %v; want 1 work", converted, err)
	}
	if got, want := tagPaths(t, people, "screen"), []string{"Action 1", "Adventure 1", "Drama 1"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("tree = %v, want %v", got, want)
	}
	if again, err := people.ConvertClassificationGenres(t.Context(), func(string) string { return "screen" }); err != nil || again != 0 {
		t.Fatalf("a second run converted %d, %v; want nothing left", again, err)
	}
}

// A chip matches a work carrying the tag or one below it; a negated chip leaves such works out.
func TestWorksList_FiltersByTagChipsWithTheirSubtree(t *testing.T) {
	opened, _ := newLibrary(t)
	people := library.NewPeople(opened)
	if err := people.SeedGenreTree(t.Context(), "music", 1, musicTree); err != nil {
		t.Fatalf("SeedGenreTree: %v", err)
	}
	metal, rap, _ := createWork(t, opened, "music", "Metal album"), createWork(t, opened, "music", "Rap album"), createWork(t, opened, "music", "Plain album")
	for work, genre := range map[int64]string{metal.ID: "Metal", rap.ID: "rap"} {
		if err := people.AssignGenres(t.Context(), work, "music", []library.GenreLink{{Name: genre}}); err != nil {
			t.Fatalf("AssignGenres: %v", err)
		}
	}
	ids := tagIDs(t, people)
	titles := func(filter library.WorkFilter) []string {
		rows, err := library.NewWorks(opened).List(t.Context(), filter, library.WorkCursor{}, 10)
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		var got []string
		for _, row := range rows {
			got = append(got, row.CanonicalTitle)
		}
		return got
	}
	if got, want := titles(library.WorkFilter{TagIDs: []int64{ids["Rock"]}}), []string{"Metal album"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Rock = %v, want %v (Metal is below it)", got, want)
	}
	if got, want := titles(library.WorkFilter{ExcludedTagIDs: []int64{ids["Rock"]}}), []string{"Plain album", "Rap album"}; !reflect.DeepEqual(got, want) {
		t.Errorf("not Rock = %v, want %v", got, want)
	}
	if got := titles(library.WorkFilter{TagIDs: []int64{ids["Rock"], ids["Hip Hop"]}}); len(got) != 0 {
		t.Errorf("Rock and Hip Hop = %v, want none: chips must all hold", got)
	}
}

// A library's tag filter offers the tags its works carry and the tags above them, counted for that library only.
func TestTagsInCategories_CountsTheLibrarysWorks(t *testing.T) {
	opened, _ := newLibrary(t)
	people := library.NewPeople(opened)
	if err := people.SeedGenreTree(t.Context(), "music", 1, musicTree); err != nil {
		t.Fatal(err)
	}
	for title, entry := range map[string]struct {
		genre    string
		category int64
	}{"Loud": {"Metal", 1}, "Plain": {"Rock", 1}, "Elsewhere": {"rap", 2}} {
		work := createWork(t, opened, "music", title)
		if err := people.AssignGenres(t.Context(), work.ID, "music", []library.GenreLink{{Name: entry.genre}}); err != nil {
			t.Fatal(err)
		}
		createDesiredInCategory(t, opened, work.ID, entry.category)
	}
	tags, err := library.NewWorks(opened).TagsInCategories(t.Context(), []int64{1})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, tag := range tags {
		got = append(got, tag.Name+" "+strconv.FormatInt(tag.Works, 10))
	}
	if want := []string{"Metal 1", "Rock 2"}; !reflect.DeepEqual(got, want) {
		t.Errorf("library 1's tags = %v, want %v (Rock counts the metal album too, Hip Hop is another library's)", got, want)
	}
}

// A name in another script has no a-z in it: each is its own tag all the same.
func TestCreateTag_NamesInOtherScriptsAreTagsOfTheirOwn(t *testing.T) {
	opened, _ := newLibrary(t)
	people := library.NewPeople(opened)
	seen := map[int64]string{}
	for _, name := range []string{"\u97f3\u697d", "\u0420\u043e\u043a", "Rock"} {
		id, err := people.CreateTag(t.Context(), name, "", 0)
		if err != nil {
			t.Fatalf("CreateTag(%q): %v", name, err)
		}
		if other, taken := seen[id]; taken {
			t.Errorf("%q and %q are one tag", name, other)
		}
		seen[id] = name
	}
	if _, err := people.CreateTag(t.Context(), "\u97f3\u697d", "", 0); !errors.Is(err, library.ErrTagExists) {
		t.Errorf("the same name again = %v, want ErrTagExists", err)
	}
	if _, err := people.CreateTag(t.Context(), "?!", "", 0); !errors.Is(err, library.ErrTagName) {
		t.Errorf("a name without a letter = %v, want ErrTagName", err)
	}
}
