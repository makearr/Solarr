package library_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
)

func TestACollectionMadeByHandHoldsWorksOfItsLibraryAndNoOtherKindIsEditable(t *testing.T) {
	opened, _ := newLibrary(t)
	series := library.NewSeries(opened)
	desired := library.NewDesired(opened)
	franchises := library.NewFranchises(opened)
	result, err := series.Upsert(t.Context(), seriesAt, sampleSeries())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := desired.EnsureSeasonItem(t.Context(), library.SeasonRequest{WorkID: result.WorkID, MediaRef: "s01", SortKey: "s01", CategoryID: 1, ProfileID: 1, Monitored: true}); err != nil {
		t.Fatal(err)
	}

	id, err := franchises.Create(t.Context(), "tv", 1, "Spin-offs")
	if err != nil {
		t.Fatal(err)
	}
	listed, err := franchises.InCategory(t.Context(), "tv", 1)
	if err != nil || len(listed) != 1 || listed[0].Kind != library.CustomKind || len(listed[0].Members) != 0 {
		t.Fatalf("an empty collection of the library is listed: %+v, %v", listed, err)
	}
	if other, _ := franchises.InCategory(t.Context(), "tv", 2); len(other) != 0 {
		t.Errorf("another library does not see it: %+v", other)
	}
	if err := franchises.AddMember(t.Context(), id, result.WorkID); err != nil {
		t.Fatal(err)
	}
	if err := franchises.Rename(t.Context(), id, "Spin-offs and sequels"); err != nil {
		t.Fatal(err)
	}
	listed, _ = franchises.InCategory(t.Context(), "tv", 1)
	if len(listed) != 1 || listed[0].Name != "Spin-offs and sequels" || len(listed[0].Members) != 1 || listed[0].Members[0].WorkID != result.WorkID {
		t.Errorf("after adding and renaming: %+v", listed)
	}

	provider, err := franchises.Join(t.Context(), "tv", "wikidata", "Q1", "A franchise", result.WorkID)
	if err != nil {
		t.Fatal(err)
	}
	if err := franchises.Rename(t.Context(), provider, "Mine now"); err != nil {
		t.Fatalf("renaming a provider's collection = %v", err)
	}
	if _, err := franchises.Join(t.Context(), "tv", "wikidata", "Q1", "A franchise", result.WorkID); err != nil {
		t.Fatal(err)
	}
	if got, err := franchises.Get(t.Context(), provider); err != nil || got.Name != "Mine now" {
		t.Errorf("after the provider names it again = %+v, %v; want the name a person gave it", got, err)
	}
	if err := franchises.AddMember(t.Context(), provider, result.WorkID); err != nil {
		t.Fatalf("filling a provider's collection = %v", err)
	}
	if err := franchises.RemoveFromFranchise(t.Context(), provider, []int64{result.WorkID}); err != nil {
		t.Fatal(err)
	}
	if members, err := franchises.MembersOf(t.Context(), provider); err != nil || len(members) != 1 {
		t.Errorf("members after a pass drops the work = %v, %v; want the one a person added to stay", members, err)
	}
	if err := franchises.RemoveMember(t.Context(), id, result.WorkID); err != nil {
		t.Fatal(err)
	}
	if err := franchises.Delete(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	if listed, _ = franchises.InCategory(t.Context(), "tv", 1); len(listed) != 1 || listed[0].ID != provider {
		t.Errorf("only the provider's collection is left: %+v", listed)
	}
}

func TestSameNamedCollectionsOfOneSourceMergeIntoTheFirst(t *testing.T) {
	opened, _ := newLibrary(t)
	series := library.NewSeries(opened)
	franchises := library.NewFranchises(opened)
	first, err := series.Upsert(t.Context(), seriesAt, sampleSeries())
	if err != nil {
		t.Fatal(err)
	}
	keep, err := franchises.Join(t.Context(), "tv", "book:series", "B01", "Awaken Online", first.WorkID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := franchises.Join(t.Context(), "tv", "book:series", "B02", "awaken online", first.WorkID); err != nil {
		t.Fatal(err)
	}
	other, err := franchises.Join(t.Context(), "tv", "book:series", "B03", "Another Series", first.WorkID)
	if err != nil {
		t.Fatal(err)
	}
	removed, err := franchises.MergeSameNamed(t.Context(), "tv", "book:series")
	if err != nil || removed != 1 {
		t.Fatalf("MergeSameNamed = %d, %v, want one removed", removed, err)
	}
	_, _ = keep, other
	if again, _ := franchises.MergeSameNamed(t.Context(), "tv", "book:series"); again != 0 {
		t.Errorf("a second merge removed %d, want none", again)
	}
}

func TestAProvidersCollectionAPersonDeletedOrTookAWorkOutOfStaysSoOnRefresh(t *testing.T) {
	opened, _ := newLibrary(t)
	series := library.NewSeries(opened)
	franchises := library.NewFranchises(opened)
	refresh := func(title, tvdb string) int64 {
		t.Helper()
		write := sampleSeries()
		write.Work.CanonicalTitle, write.Work.SortTitle = title, title
		write.IDs = []library.ExternalIDWrite{{Provider: "tvdb", ExternalID: tvdb}}
		write.Franchise = &library.SeriesFranchiseWrite{Provider: "tmdb:collection", ExternalID: "10", Name: "Example Collection"}
		result, err := series.Upsert(t.Context(), seriesAt, write)
		if err != nil {
			t.Fatal(err)
		}
		return result.WorkID
	}
	collectionOf := func() (int64, []int64) {
		t.Helper()
		summaries, err := franchises.Summaries(t.Context(), "tv")
		if err != nil {
			t.Fatal(err)
		}
		if len(summaries) == 0 {
			return 0, nil
		}
		members, err := franchises.MembersOf(t.Context(), summaries[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		return summaries[0].ID, members
	}
	first, second := refresh("First", "1"), refresh("Second", "2")
	id, members := collectionOf()
	if len(members) != 2 {
		t.Fatalf("members = %v, want both works", members)
	}

	if err := franchises.Dismiss(t.Context(), id, first); err != nil {
		t.Fatal(err)
	}
	refresh("First", "1")
	refresh("Second", "2")
	if _, members := collectionOf(); len(members) != 1 || members[0] != second {
		t.Errorf("after a refresh, members = %v, want only %d: the work taken out stays out", members, second)
	}

	if err := franchises.DeleteFranchise(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	refresh("First", "1")
	refresh("Second", "2")
	if again, members := collectionOf(); again != 0 {
		t.Errorf("after a refresh, collection %d with %v exists, want the deleted one never made again", again, members)
	}
	if joined, err := franchises.Join(t.Context(), "tv", "tmdb:collection", "10", "Example Collection", second); err != nil || joined != 0 {
		t.Errorf("Join = %d, %v, want 0: the collection was deleted", joined, err)
	}
}

func TestLinkedCollectionsSeeEachOtherAndTheLinkFollowsAMergeAndADelete(t *testing.T) {
	opened, _ := newLibrary(t)
	franchises := library.NewFranchises(opened)
	film, _ := franchises.Create(t.Context(), "movie", 1, "Space films")
	series, _ := franchises.Create(t.Context(), "tv", 2, "Space series")
	spare, _ := franchises.Create(t.Context(), "tv", 2, "Space series again")
	if err := franchises.LinkCollections(t.Context(), film, film); err == nil {
		t.Error("a collection linked to itself")
	}
	if err := franchises.LinkCollections(t.Context(), film, series); err != nil {
		t.Fatal(err)
	}
	if err := franchises.LinkCollections(t.Context(), series, film); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[int64]int64{film: series, series: film} {
		if got, err := franchises.LinkedWith(t.Context(), id); err != nil || len(got) != 1 || got[0] != want {
			t.Errorf("links of %d = %v, %v; want [%d]", id, got, err, want)
		}
	}
	if err := franchises.MergeFranchises(t.Context(), spare, []int64{series}); err != nil {
		t.Fatal(err)
	}
	if got, _ := franchises.LinkedWith(t.Context(), film); len(got) != 1 || got[0] != spare {
		t.Errorf("after the merge the film collection is linked with %v, want [%d]", got, spare)
	}
	if err := franchises.UnlinkCollections(t.Context(), spare, film); err != nil {
		t.Fatal(err)
	}
	if got, _ := franchises.LinkedWith(t.Context(), film); len(got) != 0 {
		t.Errorf("still linked: %v", got)
	}
}

// DB-13: a merge keeps what a person made by hand and what they switched on.
func TestMergeFranchisesKeepsHandMembersMonitoringAndHandLinks(t *testing.T) {
	opened, _ := newLibrary(t)
	franchises := library.NewFranchises(opened)
	result, err := library.NewSeries(opened).Upsert(t.Context(), seriesAt, sampleSeries())
	if err != nil {
		t.Fatal(err)
	}
	keep, _ := franchises.CreateAuto(t.Context(), "tv", "Kept")
	drop, _ := franchises.CreateAuto(t.Context(), "tv", "Dropped")
	other, _ := franchises.CreateAuto(t.Context(), "movie", "Films")
	if err := franchises.AddMember(t.Context(), drop, result.WorkID); err != nil {
		t.Fatal(err)
	}
	if err := franchises.SetMonitored(t.Context(), drop, true, 0); err != nil {
		t.Fatal(err)
	}
	if err := franchises.LinkCollections(t.Context(), drop, other); err != nil {
		t.Fatal(err)
	}

	if err := franchises.MergeFranchises(t.Context(), keep, []int64{drop}); err != nil {
		t.Fatal(err)
	}
	var byHand int64
	if err := opened.Read().QueryRowContext(t.Context(), `SELECT by_hand FROM collection_member WHERE collection_id = ? AND work_id = ?`, keep, result.WorkID).Scan(&byHand); err != nil || byHand != 1 {
		t.Errorf("by_hand of the moved member = %d, %v; want 1", byHand, err)
	}
	if row, err := franchises.Get(t.Context(), keep); err != nil || !row.Monitored {
		t.Errorf("kept franchise = %+v, %v; want monitored", row, err)
	}
	if pruned, err := franchises.PruneCollectionLinks(t.Context()); err != nil || pruned != 0 {
		t.Errorf("pruned %d, %v; want the hand-made link kept", pruned, err)
	}
	if got, _ := franchises.LinkedWith(t.Context(), other); len(got) != 1 || got[0] != keep {
		t.Errorf("films linked with %v, want [%d]", got, keep)
	}
}

func TestMergeFranchisesCarriesDeclaredKeysAndRefusesACrossover(t *testing.T) {
	opened, _ := newLibrary(t)
	franchises := library.NewFranchises(opened)
	keep, _ := franchises.CreateAuto(t.Context(), "tv", "Kept")
	drop, _ := franchises.CreateAuto(t.Context(), "tv", "Dropped")
	if err := opened.Write(t.Context(), store.PrioNormal, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO collection_declared_key (collection_id, provider, external_id) VALUES (?, 'tmdb', '77')`, drop)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	if err := franchises.MergeFranchises(t.Context(), keep, []int64{drop}); err != nil {
		t.Fatal(err)
	}
	var kept int
	if err := opened.Read().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM collection_declared_key WHERE collection_id = ? AND provider = 'tmdb' AND external_id = '77'`, keep).Scan(&kept); err != nil || kept != 1 {
		t.Errorf("declared keys on the kept franchise = %d, %v; want the dropped one's key", kept, err)
	}

	crossover, _ := franchises.CreateAuto(t.Context(), "tv", "Crossover")
	another, _ := franchises.CreateAuto(t.Context(), "tv", "Another")
	if err := opened.Write(t.Context(), store.PrioNormal, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE collection SET kind = ? WHERE id = ?`, library.CrossoverKind, crossover)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := franchises.MergeFranchises(t.Context(), another, []int64{crossover}); err == nil {
		t.Error("merging a crossover collection succeeded, want a refusal")
	}
}

func TestMergeOverlappingFoldsTwoCollectionsOfOneFranchiseKeepingBothProviderIDs(t *testing.T) {
	opened, _ := newLibrary(t)
	franchises := library.NewFranchises(opened)
	result, err := library.NewSeries(opened).Upsert(t.Context(), seriesAt, sampleSeries())
	if err != nil {
		t.Fatal(err)
	}
	first, _ := franchises.CreateAuto(t.Context(), "tv", "Space")
	second, _ := franchises.CreateAuto(t.Context(), "tv", "Space series")
	lone, _ := franchises.CreateAuto(t.Context(), "tv", "Elsewhere")
	for _, id := range []int64{first, second} {
		if err := franchises.AddMember(t.Context(), id, result.WorkID); err != nil {
			t.Fatal(err)
		}
	}
	for id, provider := range map[int64]string{first: "alpha", second: "beta"} {
		if _, err := opened.Read().ExecContext(t.Context(), `INSERT INTO collection_external_id (provider, external_id, collection_id) VALUES (?, 'x', ?)`, provider, id); err != nil {
			t.Fatal(err)
		}
	}
	removed, err := franchises.MergeOverlapping(t.Context())
	if err != nil || removed != 1 {
		t.Fatalf("MergeOverlapping = %d, %v; want 1", removed, err)
	}
	var providers int
	if err := opened.Read().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM collection_external_id WHERE collection_id = ? AND provider IN ('alpha', 'beta')`, first).Scan(&providers); err != nil || providers != 2 {
		t.Errorf("kept collection holds %d provider ids, %v; want 2", providers, err)
	}
	if _, err := franchises.Get(t.Context(), lone); err != nil {
		t.Errorf("the collection with no members was touched: %v", err)
	}
}

func TestAWorkFiledUnderAnotherMediaTypesFranchiseMovesToItsOwnSibling(t *testing.T) {
	opened, _ := newLibrary(t)
	series := library.NewSeries(opened)
	franchises := library.NewFranchises(opened)
	work, err := series.Upsert(t.Context(), seriesAt, sampleSeries())
	if err != nil {
		t.Fatal(err)
	}
	wrong, err := franchises.Join(t.Context(), "movie", "book:series", "B01", "Example Saga", work.WorkID)
	if err != nil {
		t.Fatal(err)
	}
	moved, err := franchises.AlignMembersToFormat(t.Context())
	if err != nil || moved != 1 {
		t.Fatalf("AlignMembersToFormat = %d, %v, want one moved", moved, err)
	}
	if members, _ := franchises.MembersOf(t.Context(), wrong); len(members) != 0 {
		t.Errorf("the wrong franchise still holds %v", members)
	}
	right, err := franchises.FranchiseMemberships(t.Context(), "tv")
	if err != nil || len(right) != 1 || right[0].WorkID != work.WorkID || right[0].CollectionID == wrong {
		t.Errorf("the work's own franchises = %+v, %v, want one sibling holding it", right, err)
	}
	if again, _ := franchises.AlignMembersToFormat(t.Context()); again != 0 {
		t.Errorf("a second pass moved %d, want none", again)
	}
}
