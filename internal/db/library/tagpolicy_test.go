package library_test

import (
	"context"
	"reflect"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

func assignTag(t *testing.T, opened *store.Store, tagID int64, subjectType string, subjectID int64) {
	t.Helper()
	write(t, opened, func(ctx context.Context, q *librarydb.Queries) error {
		return q.AssignTag(ctx, librarydb.AssignTagParams{TagID: tagID, SubjectType: subjectType, SubjectID: subjectID, Source: "user"})
	})
}

// taggedAlbum is an album tagged "Live" (below "Kept") whose artist is tagged "Alpha".
func taggedAlbum(t *testing.T, opened *store.Store) (album, kept, live, alpha int64) {
	t.Helper()
	people := library.NewPeople(opened)
	work := createWork(t, opened, "music", "Invented Album")
	artist, err := people.ResolvePerson(t.Context(), firstSeen, library.PersonLink{Provider: "test", ExternalID: "ada", Person: library.PersonIdentity{Name: "Ada Vale"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := people.AddLeadCredit(t.Context(), work.ID, artist, "artist"); err != nil {
		t.Fatal(err)
	}
	tag := func(name string, parent int64) int64 {
		id, err := people.CreateTag(t.Context(), name, "", parent)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	kept = tag("Kept", 0)
	live = tag("Live", kept)
	alpha = tag("Alpha", 0)
	assignTag(t, opened, live, "work", work.ID)
	assignTag(t, opened, alpha, "person", artist)
	return work.ID, kept, live, alpha
}

func TestTagsInEffect_ItsOwnBeforeInheritedAndNearerBeforeFurther(t *testing.T) {
	opened, _ := newLibrary(t)
	album, kept, live, alpha := taggedAlbum(t, opened)
	got, err := library.TagsInEffect(t.Context(), opened, album)
	if err != nil {
		t.Fatal(err)
	}
	want := []library.TagInEffect{
		{ID: live, Name: "Live"},
		{ID: kept, Name: "Kept", Depth: 1},
		{ID: alpha, Name: "Alpha", Via: "Ada Vale"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("tags in effect = %+v, want %+v", got, want)
	}
}

func TestReleaseFilters_AWorkWithoutRulesTakesThoseOfItsTagsAndTheTagsAbove(t *testing.T) {
	opened, _ := newLibrary(t)
	album, kept, live, alpha := taggedAlbum(t, opened)
	filters := library.NewReleaseFilters(opened)
	people := library.NewPeople(opened)
	loose, err := people.CreateTag(t.Context(), "Loose", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	for tag, value := range map[int64]string{kept: "above", alpha: "artists", loose: "elsewhere"} {
		subject := library.Subject{Type: library.SubjectTag, ID: tag}
		if err := filters.ReplaceOfSubject(t.Context(), subject, []library.ReleaseFilter{{Kind: "must_not_contain", Value: value}}); err != nil {
			t.Fatal(err)
		}
	}
	values := func() []string {
		got, err := filters.ForWork(t.Context(), album)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, filter := range got {
			out = append(out, filter.Value)
		}
		slices.Sort(out)
		return out
	}
	if got := values(); !slices.Equal(got, []string{"above", "artists"}) {
		t.Fatalf("inherited = %v; want the parent tag's and the artist's tag's", got)
	}
	if err := filters.Replace(t.Context(), album, []library.ReleaseFilter{{Kind: "must_not_contain", Value: "own"}}); err != nil {
		t.Fatal(err)
	}
	if got := values(); !slices.Equal(got, []string{"own"}) {
		t.Errorf("with rules of its own = %v, want those alone", got)
	}
	// A merged tag's rules move with it.
	if err := people.MergeTag(t.Context(), loose, live); err != nil {
		t.Fatal(err)
	}
	moved, err := filters.ListOfSubject(t.Context(), library.Subject{Type: library.SubjectTag, ID: live})
	if err != nil || len(moved) != 1 || moved[0].Value != "elsewhere" {
		t.Errorf("after the merge the tag keeps %+v, %v", moved, err)
	}
}
