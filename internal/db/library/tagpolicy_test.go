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

func TestWithheldIndexers_OneLimitedToTagsServesOnlyWorksCarryingOne(t *testing.T) {
	opened, _ := newLibrary(t)
	album, kept, _, alpha := taggedAlbum(t, opened)
	people := library.NewPeople(opened)
	loose, err := people.CreateTag(t.Context(), "Loose", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	policies := library.NewTagPolicies(opened)
	set := func(tag int64, indexers ...int64) {
		if err := policies.Replace(t.Context(), tag, library.TagPolicy{IndexerIDs: indexers}); err != nil {
			t.Fatal(err)
		}
	}
	withheld := func() map[int64]bool {
		got, err := library.WithheldIndexers(t.Context(), opened, album)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := withheld(); got != nil {
		t.Fatalf("with no limits = %v, want nothing withheld", got)
	}
	// 1: the album's tag's parent. 2: an unrelated tag. 3: an unrelated tag and the artist's.
	set(kept, 1)
	set(loose, 2, 3)
	set(alpha, 3)
	if got, want := withheld(), map[int64]bool{1: false, 2: true, 3: false}; !reflect.DeepEqual(got, want) {
		t.Errorf("withheld = %v, want %v", got, want)
	}
	if err := library.NewUsage(opened).ForgetIndexer(t.Context(), 2); err != nil {
		t.Fatal(err)
	}
	if got, err := policies.Of(t.Context(), loose); err != nil || !slices.Equal(got.IndexerIDs, []int64{3}) {
		t.Errorf("after the indexer is gone = %+v, %v", got, err)
	}
	if err := people.MergeTag(t.Context(), loose, kept); err != nil {
		t.Fatal(err)
	}
	if got, err := policies.Of(t.Context(), kept); err != nil || !slices.Equal(got.IndexerIDs, []int64{1, 3}) {
		t.Errorf("after the merge = %+v, %v", got, err)
	}
}

func TestProfilesByTag_TheNearestTagDecidesAmongTheUsableOnes(t *testing.T) {
	opened, _ := newLibrary(t)
	album, kept, live, alpha := taggedAlbum(t, opened)
	policies := library.NewTagPolicies(opened)
	for tag, profiles := range map[int64][]int64{alpha: {1}, kept: {2}, live: {9, 3}} {
		if err := policies.Replace(t.Context(), tag, library.TagPolicy{ProfileIDs: profiles}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := library.ProfilesByTag(t.Context(), opened, album, func(id int64) bool { return id != 9 })
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for _, chosen := range got {
		ids = append(ids, chosen.ProfileID)
	}
	if !slices.Equal(ids, []int64{3, 2, 1}) {
		t.Errorf("profiles = %v, want the tag on the work, then its parent, then the artist's", ids)
	}
	usage := library.NewUsage(opened)
	if count, err := usage.TagsOnProfile(t.Context(), 2); err != nil || count != 1 {
		t.Errorf("tags on profile 2 = %d, %v", count, err)
	}
	if err := usage.RepointProfile(t.Context(), 2, 7); err != nil {
		t.Fatal(err)
	}
	if got, err := policies.Of(t.Context(), kept); err != nil || !slices.Equal(got.ProfileIDs, []int64{7}) {
		t.Errorf("after the repoint = %+v, %v", got, err)
	}
	// A merge gives a tag without a profile the other's, and leaves one that chose.
	people := library.NewPeople(opened)
	bare, err := people.CreateTag(t.Context(), "Bare", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := people.MergeTag(t.Context(), alpha, bare); err != nil {
		t.Fatal(err)
	}
	if got, err := policies.Of(t.Context(), bare); err != nil || !slices.Equal(got.ProfileIDs, []int64{1}) {
		t.Errorf("merged into a tag without one = %+v, %v", got, err)
	}
	if err := people.MergeTag(t.Context(), bare, kept); err != nil {
		t.Fatal(err)
	}
	if got, err := policies.Of(t.Context(), kept); err != nil || !slices.Equal(got.ProfileIDs, []int64{7}) {
		t.Errorf("merged into a tag with one = %+v, %v", got, err)
	}
}

func TestWithheldWebhooks_OneLimitedToTagsHearsOnlyOfWorksCarryingOne(t *testing.T) {
	opened, _ := newLibrary(t)
	album, kept, _, alpha := taggedAlbum(t, opened)
	people := library.NewPeople(opened)
	loose, err := people.CreateTag(t.Context(), "Loose", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	policies := library.NewTagPolicies(opened)
	for tag, webhooks := range map[int64][]int64{kept: {1}, loose: {2, 3}, alpha: {3}} {
		if err := policies.Replace(t.Context(), tag, library.TagPolicy{WebhookIDs: webhooks}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := policies.WithheldWebhooks(t.Context(), album)
	if want := map[int64]bool{1: false, 2: true, 3: false}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("withheld = %v, %v; want %v", got, err, want)
	}
	if err := library.NewUsage(opened).ForgetWebhook(t.Context(), 2); err != nil {
		t.Fatal(err)
	}
	if err := people.MergeTag(t.Context(), loose, kept); err != nil {
		t.Fatal(err)
	}
	if got, err := policies.Of(t.Context(), kept); err != nil || !slices.Equal(got.WebhookIDs, []int64{1, 3}) {
		t.Errorf("after the webhook went and the merge = %+v, %v", got, err)
	}
}

func TestSetSubjectUserTags_AnArtistsTagsAreInEffectOnTheirWorks(t *testing.T) {
	opened, _ := newLibrary(t)
	album, _, _, _ := taggedAlbum(t, opened)
	people := library.NewPeople(opened)
	artist, err := people.ResolvePerson(t.Context(), firstSeen, library.PersonLink{Provider: "test", ExternalID: "ada", Person: library.PersonIdentity{Name: "Ada Vale"}})
	if err != nil {
		t.Fatal(err)
	}
	subject := library.Subject{Type: "person", ID: artist}
	if err := people.SetSubjectUserTags(t.Context(), subject, "", []string{"Vinyl"}); err != nil {
		t.Fatal(err)
	}
	held, err := people.SubjectUserTags(t.Context(), subject)
	if err != nil || len(held) != 1 || held[0].Name != "Vinyl" {
		t.Fatalf("the artist's tags = %+v, %v", held, err)
	}
	tags, err := library.TagsInEffect(t.Context(), opened, album)
	if err != nil {
		t.Fatal(err)
	}
	var inherited []string
	for _, tag := range tags {
		if tag.Via == "Ada Vale" {
			inherited = append(inherited, tag.Name)
		}
	}
	// "Alpha" was put there by the fixture under the same source, so the new set replaced it.
	if !slices.Equal(inherited, []string{"Vinyl"}) {
		t.Errorf("inherited = %v, want the artist's new tag alone", inherited)
	}
}
