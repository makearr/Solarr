package library_test

import (
	"context"
	"database/sql"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

func localArtist(t *testing.T, people library.People, name string) int64 {
	t.Helper()
	id, err := people.ResolvePerson(t.Context(), firstSeen, library.PersonLink{
		Provider: "local:artist", ExternalID: name, Person: library.PersonIdentity{Name: name},
	})
	if err != nil {
		t.Fatalf("ResolvePerson(%q): %v", name, err)
	}
	return id
}

func TestPlanArtistMerges_LocalArtistsJoinTheIdentifiedOneByNameOrAlias(t *testing.T) {
	opened, _ := newLibrary(t)
	people := library.NewPeople(opened)
	identified := resolvePersonNamed(t, people, "artist-1", "Vutu Doci")
	if err := people.BackfillDetails(t.Context(), identified, library.PersonIdentity{Name: "Vutu Doci", Aliases: []string{"Vudu Doci"}}); err != nil {
		t.Fatalf("BackfillDetails: %v", err)
	}
	byAlias := localArtist(t, people, "vudu-doci")
	byName := localArtist(t, people, "VUTU DOCI")
	other := localArtist(t, people, "Katupoken")
	for index, personID := range []int64{identified, byAlias, byName, other} {
		work := createWork(t, opened, "music", "Album "+string(rune('A'+index)))
		createDesiredInCategory(t, opened, work.ID, 1)
		if err := people.AddLeadCredit(t.Context(), work.ID, personID, "artist"); err != nil {
			t.Fatalf("AddCredit: %v", err)
		}
	}

	merges, err := people.PlanArtistMerges(t.Context(), 1)
	if err != nil {
		t.Fatalf("PlanArtistMerges: %v", err)
	}
	if len(merges) != 2 || merges[0].LoserID != byAlias || merges[1].LoserID != byName ||
		merges[0].WinnerID != identified || merges[1].WinnerID != identified {
		t.Fatalf("merges = %+v, want the alias and the name match folded into %d, Katupoken left", merges, identified)
	}
	elsewhere, err := people.PlanArtistMerges(t.Context(), 2)
	if err != nil || len(elsewhere) != 0 {
		t.Fatalf("another library planned %+v (err %v), want nothing", elsewhere, err)
	}

	if err := people.MergeArtists(t.Context(), merges); err != nil {
		t.Fatalf("MergeArtists: %v", err)
	}
	queries := librarydb.New(opened.Read())
	if _, err := queries.GetPerson(t.Context(), byAlias); err == nil {
		t.Errorf("loser %d still exists", byAlias)
	}
	again, err := people.ResolveFolderArtist(t.Context(), firstSeen, "local:artist", "vudu-doci")
	if err != nil || again != identified {
		t.Errorf("the old folder name resolves to %d (err %v), want the winner %d", again, err, identified)
	}
	if left, _ := people.PlanArtistMerges(t.Context(), 1); len(left) != 0 {
		t.Errorf("a second plan still holds %+v", left)
	}
}

func TestPlanArtistMerges_LocalNamesAlikeMergeIntoTheOneWithMostAlbums(t *testing.T) {
	opened, _ := newLibrary(t)
	people := library.NewPeople(opened)
	few := localArtist(t, people, "AD XK")
	many := localArtist(t, people, "AD/XK")
	for _, plan := range []struct {
		person int64
		albums int
	}{{few, 1}, {many, 2}} {
		for range plan.albums {
			work := createWork(t, opened, "music", "Album")
			createDesiredInCategory(t, opened, work.ID, 1)
			if err := people.AddLeadCredit(t.Context(), work.ID, plan.person, "artist"); err != nil {
				t.Fatalf("AddCredit: %v", err)
			}
		}
	}

	merges, err := people.PlanArtistMerges(t.Context(), 1)
	if err != nil {
		t.Fatalf("PlanArtistMerges: %v", err)
	}
	if len(merges) != 1 || merges[0].LoserID != few || merges[0].WinnerID != many {
		t.Fatalf("merges = %+v, want %d folded into %d", merges, few, many)
	}
}

func TestPlanArtistMerges_LeavesAnArtistAlsoInAnotherLibrary(t *testing.T) {
	opened, _ := newLibrary(t)
	people := library.NewPeople(opened)
	identified := resolvePersonNamed(t, people, "artist-1", "Vutu Doci")
	local := localArtist(t, people, "Vutu Doci")
	for _, credit := range []struct{ person, category int64 }{{identified, 1}, {local, 1}, {local, 2}} {
		work := createWork(t, opened, "music", "Album")
		createDesiredInCategory(t, opened, work.ID, credit.category)
		if err := people.AddLeadCredit(t.Context(), work.ID, credit.person, "artist"); err != nil {
			t.Fatalf("AddCredit: %v", err)
		}
	}
	merges, err := people.PlanArtistMerges(t.Context(), 1)
	if err != nil || len(merges) != 0 {
		t.Fatalf("merges = %+v (err %v), want none: the local artist has work in library 2", merges, err)
	}
}

func TestLinkWikidata_TheSameQIDMergesTheTwoAndTheMusicArtistSurvives(t *testing.T) {
	opened, _ := newLibrary(t)
	people := library.NewPeople(opened)
	actor, err := people.ResolvePerson(t.Context(), firstSeen, library.PersonLink{
		Provider: "tmdb", ExternalID: "1", Person: library.PersonIdentity{Name: "Placeholder"},
	})
	if err != nil {
		t.Fatalf("ResolvePerson actor: %v", err)
	}
	if err := people.BackfillDetails(t.Context(), actor, library.PersonIdentity{Name: "Vutu Doci"}); err != nil {
		t.Fatalf("BackfillDetails actor: %v", err)
	}
	artist := resolvePersonNamed(t, people, "artist-1", "Placeholder artist")
	if err := people.BackfillDetails(t.Context(), artist, library.PersonIdentity{Name: "Vutu Doci"}); err != nil {
		t.Fatalf("BackfillDetails artist: %v", err)
	}
	if _, err := people.LinkWikidata(t.Context(), artist, "q42"); err != nil {
		t.Fatalf("LinkWikidata artist: %v", err)
	}
	if survivor, err := people.LinkWikidata(t.Context(), artist, "Q42"); err != nil || survivor != artist {
		t.Fatalf("relinking own QID = %d, %v; want %d", survivor, err, artist)
	}
	survivor, err := people.LinkWikidata(t.Context(), actor, "Q42")
	if err != nil || survivor != artist {
		t.Fatalf("LinkWikidata actor = %d, %v; want survivor %d", survivor, err, artist)
	}
	if _, err := librarydb.New(opened.Read()).GetPerson(t.Context(), actor); err == nil {
		t.Errorf("merged person %d still exists", actor)
	}
	if id, found, err := people.FindByExternalID(t.Context(), "wikidata", "Q42"); err != nil || !found || id != artist {
		t.Errorf("wikidata Q42 -> %d, %v, %v; want %d", id, found, err, artist)
	}
}

// "'Weird Al' Yankovic" (TMDB) and "Weird Al Yankovic" (MusicBrainz) differ only in punctuation: the bridge asks about
// the pair, and a different name stays out.
func TestBridgeCandidates_NamesThatDifferOnlyInPunctuationMeet(t *testing.T) {
	opened, _ := newLibrary(t)
	people := library.NewPeople(opened)
	resolvePersonNamed(t, people, "artist-1", "Weird Al Yankovic")
	actor, err := people.ResolvePerson(t.Context(), firstSeen, library.PersonLink{
		Provider: "tmdb", ExternalID: "7", Person: library.PersonIdentity{Name: "'Weird Al' Yankovic"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := people.ResolvePerson(t.Context(), firstSeen, library.PersonLink{
		Provider: "tmdb", ExternalID: "8", Person: library.PersonIdentity{Name: "Someone Else"},
	}); err != nil {
		t.Fatal(err)
	}
	candidates, err := people.BridgeCandidates(t.Context(), 10)
	if err != nil || len(candidates) != 1 || candidates[0].PersonID != actor || candidates[0].TMDBID != "7" {
		t.Fatalf("candidates = %+v, err = %v, want only the actor", candidates, err)
	}
}

// Only artists that could still be somebody else are asked about: named like a person apart, and without an item.
func TestBridgeArtists_ListsTheNamesakesWithoutAnItem(t *testing.T) {
	opened, _ := newLibrary(t)
	people := library.NewPeople(opened)
	resolvePersonNamed(t, people, "artist-1", "Vutu Doci")
	resolvePersonNamed(t, people, "artist-2", "Nobody's Namesake")
	linked := resolvePersonNamed(t, people, "artist-3", "Kelo Vosa")
	if _, err := people.LinkWikidata(t.Context(), linked, "Q4"); err != nil {
		t.Fatal(err)
	}
	for id, name := range map[string]string{"7": "Vutu-Doci", "8": "Kelo-Vosa"} {
		if _, err := people.ResolvePerson(t.Context(), firstSeen, library.PersonLink{Provider: "tmdb", ExternalID: id, Person: library.PersonIdentity{Name: name}}); err != nil {
			t.Fatal(err)
		}
	}
	got, _, err := people.BridgeArtists(t.Context(), 10)
	if err != nil || !slices.Equal(got, []string{"artist-1"}) {
		t.Fatalf("artists = %v, %v; want artist-1 alone", got, err)
	}
}

// Artists Wikidata knows nothing about do not hold the window for ever: each run asks the next ones and wraps round.
func TestBridgeArtists_ContinuesBehindTheAskedOnesAndWrapsRound(t *testing.T) {
	opened, _ := newLibrary(t)
	people := library.NewPeople(opened)
	for i, name := range []string{"Vutu Doci", "Kelo Vosa", "Mira Tal"} {
		id := strconv.Itoa(i + 1)
		resolvePersonNamed(t, people, "artist-"+id, name)
		if _, err := people.ResolvePerson(t.Context(), firstSeen, library.PersonLink{Provider: "tmdb", ExternalID: id, Person: library.PersonIdentity{Name: strings.ReplaceAll(name, " ", "-")}}); err != nil {
			t.Fatal(err)
		}
	}
	// A second id of the first artist: both go in one run, whatever the limit.
	first, found, err := people.FindByExternalID(t.Context(), "musicbrainz:artist", "artist-1")
	if err != nil || !found {
		t.Fatal(err)
	}
	if err := opened.Write(t.Context(), store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).LinkPersonExternalID(ctx, librarydb.LinkPersonExternalIDParams{Provider: "musicbrainz:artist", ExternalID: "artist-0", PersonID: first})
	}); err != nil {
		t.Fatal(err)
	}
	if one, _, err := people.BridgeArtists(t.Context(), 1); err != nil || !slices.Equal(one, []string{"artist-0", "artist-1"}) {
		t.Fatalf("one wide = %v, %v; want both ids of the one person", one, err)
	}
	ask := func() []string {
		got, next, err := people.BridgeArtists(t.Context(), 2)
		if err != nil {
			t.Fatal(err)
		}
		if err := people.MarkArtistsAsked(t.Context(), next); err != nil {
			t.Fatal(err)
		}
		return got
	}
	unmarked, _, err := people.BridgeArtists(t.Context(), 2)
	if err != nil || !slices.Equal(unmarked, []string{"artist-0", "artist-1"}) {
		t.Fatalf("first = %v, %v", unmarked, err)
	}
	for i, want := range [][]string{{"artist-0", "artist-1"}, {"artist-2", "artist-3"}, {"artist-0", "artist-1"}} {
		if got := ask(); !slices.Equal(got, want) {
			t.Fatalf("run %d = %v, want %v", i+1, got, want)
		}
	}
}

func TestMergeArtists_KeepsTheHeartsAndTheArrLinksOfTheRemovedOne(t *testing.T) {
	opened, _ := newLibrary(t)
	people := library.NewPeople(opened)
	winner := resolvePersonNamed(t, people, "winner", "Vutu Doci")
	loser := resolvePersonNamed(t, people, "loser", "Vutu-Doci")
	write(t, opened, func(ctx context.Context, q *librarydb.Queries) error {
		for user, person := range map[int64]int64{1: loser, 2: winner} {
			if err := q.AddFavorite(ctx, librarydb.AddFavoriteParams{UserID: user, SubjectType: "person", SubjectID: person, CreatedAt: 1}); err != nil {
				return err
			}
		}
		return q.AddFavorite(ctx, librarydb.AddFavoriteParams{UserID: 2, SubjectType: "person", SubjectID: loser, CreatedAt: 1})
	})
	links := library.NewArrLinks(opened)
	for source, link := range map[string]library.ArrLink{"7": {LocalKind: "person", LocalID: loser}, "8": {LocalKind: "work", LocalID: loser}} {
		link.SourceKind, link.SourceID = "artist", source
		if err := links.Link(t.Context(), 1, link); err != nil {
			t.Fatal(err)
		}
	}
	if err := people.MergeArtists(t.Context(), []library.ArtistMerge{{LoserID: loser, WinnerID: winner, LoserName: "Vutu-Doci"}}); err != nil {
		t.Fatal(err)
	}
	if hearts := countRows(t, opened, "SELECT count(*) FROM favorite WHERE subject_type = 'person' AND subject_id = ?", winner); hearts != 2 {
		t.Errorf("the kept person has %d hearts, want both users'", hearts)
	}
	if left := countRows(t, opened, "SELECT count(*) FROM favorite WHERE subject_id = ?", loser); left != 0 {
		t.Errorf("%d hearts still name the removed person", left)
	}
	got, err := links.ForInstance(t.Context(), 1)
	want := []library.ArrLink{{SourceKind: "artist", SourceID: "7", LocalKind: "person", LocalID: winner}, {SourceKind: "artist", SourceID: "8", LocalKind: "work", LocalID: loser}}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("links = %+v, %v, want %+v", got, err, want)
	}
}

func TestPersonRename_MovesTheirWorksInTheArtistOrder(t *testing.T) {
	opened, queries := newLibrary(t)
	people := library.NewPeople(opened)
	artist := resolvePersonNamed(t, people, "artist-1", "Placeholder")
	other := resolvePersonNamed(t, people, "artist-2", "Other")
	mine, theirs := createWork(t, opened, "music", "Mine"), createWork(t, opened, "music", "Theirs")
	write(t, opened, func(ctx context.Context, q *librarydb.Queries) error {
		for work, person := range map[int64]int64{mine.ID: artist, theirs.ID: other} {
			if err := q.SetWorkLeadPerson(ctx, librarydb.SetWorkLeadPersonParams{
				LeadPersonID: sql.NullInt64{Int64: person, Valid: true}, LeadPersonSortName: sql.NullString{String: "old", Valid: true}, ID: work,
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err := people.BackfillDetails(t.Context(), artist, library.PersonIdentity{Name: "Zebra"}); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[int64]string{mine.ID: "Zebra", theirs.ID: "old"} {
		work, err := queries.GetWork(t.Context(), id)
		if err != nil || work.LeadPersonSortName.String != want {
			t.Errorf("work %d sorts under %q, %v, want %q", id, work.LeadPersonSortName.String, err, want)
		}
	}
}
