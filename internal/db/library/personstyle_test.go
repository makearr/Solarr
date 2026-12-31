package library_test

import (
	"reflect"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
)

func TestNameStyle_WorksSortAsTheirArtistIsShownAndAMergeKeepsTheNames(t *testing.T) {
	opened, _ := newLibrary(t)
	people, names := library.NewPeople(opened), library.NewNamesStore(opened)
	works := library.NewWorks(opened)
	ctx := t.Context()

	kept := resolvePersonNamed(t, people, "artist-kept", "Zan")
	other := resolvePersonNamed(t, people, "artist-other", "Mira")
	before := createWork(t, opened, "music", "Before The Style")
	if err := people.AddLeadCredit(ctx, before.ID, kept, "artist"); err != nil {
		t.Fatal(err)
	}
	between := createWork(t, opened, "music", "Between")
	if err := people.AddLeadCredit(ctx, between.ID, other, "artist"); err != nil {
		t.Fatal(err)
	}
	sorted := func() []string {
		t.Helper()
		rows, err := works.List(ctx, library.WorkFilter{MediaType: "music", Sort: library.WorkSortArtist}, library.WorkCursor{}, 50)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, row := range rows {
			got = append(got, row.ArtistSortName)
		}
		return got
	}

	if err := names.AnswerPerson(ctx, kept, "english", "Amber"); err != nil {
		t.Fatal(err)
	}
	if err := names.Show(ctx, "english"); err != nil {
		t.Fatal(err)
	}
	// A credit given after the style took hold sorts the same way.
	later := createWork(t, opened, "music", "After The Style")
	if err := people.AddLeadCredit(ctx, later.ID, kept, "artist"); err != nil {
		t.Fatal(err)
	}
	if got, want := sorted(), []string{"Amber", "Amber", "Mira"}; !reflect.DeepEqual(got, want) {
		t.Errorf("shown sort = %v, want %v", got, want)
	}

	if err := people.MergeArtists(ctx, []library.ArtistMerge{{LoserID: other, WinnerID: kept}}); err != nil {
		t.Fatal(err)
	}
	if got, want := sorted(), []string{"Amber", "Amber", "Amber"}; !reflect.DeepEqual(got, want) {
		t.Errorf("after the merge = %v, want %v", got, want)
	}
	person, err := people.Person(ctx, kept)
	if err != nil || person.Name != "Zan" || person.ShownName.String != "Amber" {
		t.Errorf("merged person = %q shown %q, %v", person.Name, person.ShownName.String, err)
	}

	// The page names the original first, before every other spelling.
	if err := people.BackfillDetails(ctx, kept, library.PersonIdentity{Name: "Zan", Aliases: []string{"Abel", "Zan"}}); err != nil {
		t.Fatal(err)
	}
	profile, err := people.Get(ctx, kept, nil)
	if err != nil || profile.Name != "Amber" || len(profile.Aliases) < 2 || profile.Aliases[0] != "Zan" || !slices.Contains(profile.Aliases, "Abel") || slices.Contains(profile.Aliases[1:], "Zan") {
		t.Errorf("profile = %q, also known as %v, %v; want Zan first", profile.Name, profile.Aliases, err)
	}

	// Another style shows nobody under the old one's name while they have not been asked for it.
	if err := names.Show(ctx, "romanised"); err != nil {
		t.Fatal(err)
	}
	if got, want := sorted(), []string{"Zan", "Zan", "Zan"}; !reflect.DeepEqual(got, want) {
		t.Errorf("another style, not asked yet = %v, want %v", got, want)
	}
	if err := names.Show(ctx, "english"); err != nil {
		t.Fatal(err)
	}

	if err := names.ShowOriginal(ctx); err != nil {
		t.Fatal(err)
	}
	if got, want := sorted(), []string{"Zan", "Zan", "Zan"}; !reflect.DeepEqual(got, want) {
		t.Errorf("original again = %v, want %v", got, want)
	}
}
