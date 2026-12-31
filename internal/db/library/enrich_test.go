package library_test

import (
	"context"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

func createPlaceholderEdition(t *testing.T, opened *librarydb.Queries, identity library.Identity, releaseGroupID, releaseID string) (workID, editionID int64) {
	t.Helper()
	_, err := identity.ResolveWorks(t.Context(), firstSeen, []library.WorkLink{{
		Provider: "musicbrainz:release-group", ExternalID: releaseGroupID, Confidence: 1.0,
		Work: library.WorkIdentity{MediaType: "music", CanonicalTitle: "KI Pecezinu", SortTitle: "ki pecezinu"},
		Edition: &library.EditionLink{
			Provider: "musicbrainz:release", ExternalID: releaseID, Confidence: 1.0,
			Edition: library.EditionIdentity{Kind: "unknown", Label: releaseID},
		},
	}})
	if err != nil {
		t.Fatalf("ResolveWorks: %v", err)
	}
	work, err := opened.GetWorkByExternalID(t.Context(), librarydb.GetWorkByExternalIDParams{
		Provider: "musicbrainz:release-group", ExternalID: releaseGroupID,
	})
	if err != nil {
		t.Fatalf("GetWorkByExternalID: %v", err)
	}
	edition, err := opened.GetEditionByExternalID(t.Context(), librarydb.GetEditionByExternalIDParams{
		Provider: "musicbrainz:release", ExternalID: releaseID,
	})
	if err != nil {
		t.Fatalf("GetEditionByExternalID: %v", err)
	}
	return work.ID, edition.ID
}

func TestPlaceholderEditions_ListsOnlyKindUnknown(t *testing.T) {
	opened, queries := newLibrary(t)
	identity := library.NewIdentity(opened)
	createPlaceholderEdition(t, queries, identity, "rg-1", "release-1")

	found, err := identity.PlaceholderEditions(t.Context(), 0, 10)
	if err != nil {
		t.Fatalf("PlaceholderEditions: %v", err)
	}
	if len(found) != 1 || found[0].ExternalID != "release-1" {
		t.Fatalf("PlaceholderEditions = %+v, want exactly the one placeholder", found)
	}

	if err := identity.RefineEdition(t.Context(), firstSeen.Unix(), found[0].EditionID, found[0].WorkID, nil, "", "",
		library.EditionRefinement{Kind: "official"}, nil); err != nil {
		t.Fatalf("RefineEdition: %v", err)
	}

	// A refined edition's kind is no longer 'unknown', so it must drop out of the
	// set on its own -- the whole point of not needing a separate cursor.
	remaining, err := identity.PlaceholderEditions(t.Context(), 0, 10)
	if err != nil {
		t.Fatalf("PlaceholderEditions after refine: %v", err)
	}
	if len(remaining) != 0 {
		t.Errorf("PlaceholderEditions after refine = %+v, want none left", remaining)
	}
}

func TestRefineEdition_UpdatesTheEditionRow(t *testing.T) {
	opened, queries := newLibrary(t)
	identity := library.NewIdentity(opened)
	workID, editionID := createPlaceholderEdition(t, queries, identity, "rg-2", "release-2")

	year := int64(1997)
	runtime := int64(2820000)
	err := identity.RefineEdition(t.Context(), firstSeen.Unix(), editionID, workID, nil, "", "", library.EditionRefinement{
		Kind: "official", Year: &year, Format: "CD", CatalogueNumber: "CAT-0002",
		Barcode: "5000000000012", RuntimeMs: &runtime,
	}, nil)
	if err != nil {
		t.Fatalf("RefineEdition: %v", err)
	}

	edition, err := queries.GetEdition(t.Context(), editionID)
	if err != nil {
		t.Fatalf("GetEdition: %v", err)
	}
	if edition.Kind != "official" || edition.Format.String != "CD" || edition.CatalogueNumber.String != "CAT-0002" {
		t.Errorf("edition = %+v, want the refined fields", edition)
	}
	if !edition.Year.Valid || edition.Year.Int64 != 1997 {
		t.Errorf("Year = %+v, want 1997", edition.Year)
	}
	// The label an Identifier chain resolved this edition by (the release MBID)
	// must survive refinement -- it is still what the row is found by.
	if edition.Label != "release-2" {
		t.Errorf("Label = %q, changed by refinement -- it must not be", edition.Label)
	}
}

func TestRefineEdition_KeepsWhatTellsEditionsAndTracksApart(t *testing.T) {
	opened, queries := newLibrary(t)
	identity := library.NewIdentity(opened)
	workID, editionID := createPlaceholderEdition(t, queries, identity, "rg-7", "release-7")

	err := identity.RefineEdition(t.Context(), firstSeen.Unix(), editionID, workID, nil, "", "", library.EditionRefinement{
		Kind: "official", Disambiguation: "deluxe edition", Packaging: "Digipak", Language: "eng", Script: "Latn",
	}, []library.PartIdentity{{MediaRef: "disc1:track1", SortKey: "00010001", Title: "One", MediumTitle: "Live", ArtistCredit: "A & B"}})
	if err != nil {
		t.Fatalf("RefineEdition: %v", err)
	}

	details, err := queries.ListEditionDetailsOfWork(t.Context(), workID)
	if err != nil || len(details) != 1 {
		t.Fatalf("ListEditionDetailsOfWork = %+v, %v, want one", details, err)
	}
	if want := (librarydb.EditionDetail{EditionID: editionID, Disambiguation: "deluxe edition", Packaging: "Digipak", Language: "eng", Script: "Latn"}); details[0] != want {
		t.Errorf("edition detail = %+v, want %+v", details[0], want)
	}
	shown, err := library.NewWorks(opened).Detail(t.Context(), workID)
	if err != nil || shown.Editions[0].Disambiguation != "deluxe edition" || shown.Parts[0].MediumTitle != "Live" || shown.Parts[0].ArtistCredit != "A & B" {
		t.Errorf("work detail = %+v (%v), want the edition name, disc title and track credit", shown, err)
	}
	part, err := queries.FindWorkPart(t.Context(), librarydb.FindWorkPartParams{WorkID: workID, MediaRef: "disc1:track1"})
	if err != nil {
		t.Fatalf("FindWorkPart: %v", err)
	}
	got, err := queries.GetWorkPartDetail(t.Context(), part.ID)
	if err != nil {
		t.Fatalf("GetWorkPartDetail: %v", err)
	}
	if want := (librarydb.WorkPartDetail{PartID: part.ID, MediumTitle: "Live", ArtistCredit: "A & B"}); got != want {
		t.Errorf("part detail = %+v, want %+v", got, want)
	}
}

// A release MusicBrainz merged is known by two ids; files still tagged with the old one open a placeholder
// under the label the first edition already has (seen 2026-10-09: refused by UNIQUE every hour).
func TestRefineEdition_APlaceholderThatIsAnExistingEditionFoldsIntoIt(t *testing.T) {
	opened, queries := newLibrary(t)
	identity := library.NewIdentity(opened)
	workID, first := createPlaceholderEdition(t, queries, identity, "rg-7", "release-old")
	refinement := library.EditionRefinement{Kind: "official", Format: "CD"}
	if err := identity.RefineEdition(t.Context(), firstSeen.Unix(), first, workID, nil, "", "", refinement, nil); err != nil {
		t.Fatalf("RefineEdition, first: %v", err)
	}
	_, moved, err := identity.FollowMergedIDs(t.Context(), library.MergedIDs{
		EditionID: first, EditionProvider: "musicbrainz:release", OldEditionID: "release-old", NewEditionID: "release-new",
	})
	if err != nil || !moved {
		t.Fatalf("FollowMergedIDs: moved %v, %v; want moved", moved, err)
	}
	resolve := func(externalID string) int64 {
		t.Helper()
		edition, err := queries.GetEditionByExternalID(t.Context(), librarydb.GetEditionByExternalIDParams{
			Provider: "musicbrainz:release", ExternalID: externalID,
		})
		if err != nil {
			t.Fatalf("%s resolves to nothing: %v", externalID, err)
		}
		return edition.ID
	}
	if got := [2]int64{resolve("release-old"), resolve("release-new")}; got != [2]int64{first, first} {
		t.Fatalf("old and new id resolve to %v, want both the first edition %d", got, first)
	}

	// What the live library held before the alias existed: a second placeholder under the same label.
	write(t, opened, func(ctx context.Context, q *librarydb.Queries) error {
		second, err := q.CreateEdition(ctx, librarydb.CreateEditionParams{WorkID: workID, Kind: "unknown", Label: "release-old"})
		if err != nil {
			return err
		}
		return q.LinkEditionExternalID(ctx, librarydb.LinkEditionExternalIDParams{
			Provider: "musicbrainz:release", ExternalID: "release-old", EditionID: second.ID, Confidence: 1,
		})
	})
	second := resolve("release-old")
	if second == first {
		t.Fatal("the fixture did not create a second placeholder")
	}
	if err := identity.RefineEdition(t.Context(), firstSeen.Unix(), second, workID, nil, "", "", refinement, nil); err != nil {
		t.Fatalf("RefineEdition, twin: %v", err)
	}
	editions, err := queries.ListEditions(t.Context(), workID)
	if err != nil {
		t.Fatal(err)
	}
	if len(editions) != 1 || editions[0].ID != first || resolve("release-old") != first || resolve("release-new") != first {
		t.Errorf("editions = %+v; want only the first, reached by both ids", editions)
	}
}

func TestRefineEdition_WorkYearIsSetOnlyWhenStillNull(t *testing.T) {
	opened, queries := newLibrary(t)
	identity := library.NewIdentity(opened)
	workID, editionID := createPlaceholderEdition(t, queries, identity, "rg-3", "release-3")

	first := int64(1997)
	if err := identity.RefineEdition(t.Context(), firstSeen.Unix(), editionID, workID, &first, "1997-05-21", "",
		library.EditionRefinement{Kind: "official"}, nil); err != nil {
		t.Fatalf("RefineEdition (first): %v", err)
	}
	work, err := queries.GetWork(t.Context(), workID)
	if err != nil {
		t.Fatalf("GetWork: %v", err)
	}
	if !work.Year.Valid || work.Year.Int64 != 1997 {
		t.Fatalf("Year after first refine = %+v, want 1997", work.Year)
	}

	// A later refinement (a reissue's edition, say) must not overwrite the year
	// the first one already set, but work_date has no such guard yet -- there
	// is nothing to protect it from (no manual override UI exists), so it
	// tracks whatever the most recent enrichment said.
	second := int64(2017)
	if err := identity.RefineEdition(t.Context(), firstSeen.Unix(), editionID, workID, &second, "2017-06-01", "",
		library.EditionRefinement{Kind: "official"}, nil); err != nil {
		t.Fatalf("RefineEdition (second): %v", err)
	}
	work, err = queries.GetWork(t.Context(), workID)
	if err != nil {
		t.Fatalf("GetWork: %v", err)
	}
	if work.Year.Int64 != 1997 {
		t.Errorf("Year after second refine = %d, want the original 1997 kept", work.Year.Int64)
	}

	dates, err := queries.ListWorkDates(t.Context(), workID)
	if err != nil {
		t.Fatalf("ListWorkDates: %v", err)
	}
	if len(dates) != 1 || dates[0].Kind != library.WorkDateStreet || dates[0].Date != "2017-06-01" {
		t.Fatalf("work dates = %+v, want one street date overwritten to 2017-06-01", dates)
	}
}

// Mirrors TestRefineEdition_WorkYearIsSetOnlyWhenStillNull: subtype
// follows the exact same "enrichment fills a gap, never overwrites" rule.
func TestRefineEdition_WorkPrimaryTypeIsSetOnlyWhenStillNull(t *testing.T) {
	opened, queries := newLibrary(t)
	identity := library.NewIdentity(opened)
	workID, editionID := createPlaceholderEdition(t, queries, identity, "rg-primary-type", "release-primary-type")

	if err := identity.RefineEdition(t.Context(), firstSeen.Unix(), editionID, workID, nil, "", "Album",
		library.EditionRefinement{Kind: "official"}, nil); err != nil {
		t.Fatalf("RefineEdition (first): %v", err)
	}
	work, err := queries.GetWork(t.Context(), workID)
	if err != nil {
		t.Fatalf("GetWork: %v", err)
	}
	if !work.Subtype.Valid || work.Subtype.String != "Album" {
		t.Fatalf("Subtype after first refine = %+v, want Album", work.Subtype)
	}

	if err := identity.RefineEdition(t.Context(), firstSeen.Unix(), editionID, workID, nil, "", "EP",
		library.EditionRefinement{Kind: "official"}, nil); err != nil {
		t.Fatalf("RefineEdition (second): %v", err)
	}
	work, err = queries.GetWork(t.Context(), workID)
	if err != nil {
		t.Fatalf("GetWork: %v", err)
	}
	if work.Subtype.String != "Album" {
		t.Errorf("Subtype after second refine = %q, want the original Album kept", work.Subtype.String)
	}
}

func TestSetWorkDescription_WritesTheDescription(t *testing.T) {
	opened, queries := newLibrary(t)
	identity := library.NewIdentity(opened)
	workID, _ := createPlaceholderEdition(t, queries, identity, "rg-description-1", "release-description-1")

	if err := identity.SetWorkDescription(t.Context(), firstSeen.Unix(), workID,
		"The Fura Husu of the Teke is..."); err != nil {
		t.Fatalf("SetWorkDescription: %v", err)
	}

	work, err := queries.GetWork(t.Context(), workID)
	if err != nil {
		t.Fatalf("GetWork: %v", err)
	}
	if !work.Description.Valid || work.Description.String != "The Fura Husu of the Teke is..." {
		t.Errorf("Description = %+v, want the description written", work.Description)
	}
}

func TestRefineEdition_CreatesPartsAndLinksTheirExternalID(t *testing.T) {
	opened, queries := newLibrary(t)
	identity := library.NewIdentity(opened)
	workID, editionID := createPlaceholderEdition(t, queries, identity, "rg-4", "release-4")

	runtime := int64(284400)
	err := identity.RefineEdition(t.Context(), firstSeen.Unix(), editionID, workID, nil, "", "",
		library.EditionRefinement{Kind: "official"}, []library.PartIdentity{
			{
				MediaRef: "disc1:track1", SortKey: "00010001", Title: "Sesoge", RuntimeMs: &runtime,
				ExternalID: &library.PartExternalID{
					Provider: "musicbrainz:recording", ExternalID: "04f5ec2b-3222-4ab9-82eb-989f27b4287b", Confidence: 1.0,
				},
				AlsoKnownAs: []library.PartExternalID{{Provider: "isrc", ExternalID: "XXA000000001", Confidence: 1.0}},
			},
		})
	if err != nil {
		t.Fatalf("RefineEdition: %v", err)
	}

	part, err := queries.FindWorkPart(t.Context(), librarydb.FindWorkPartParams{WorkID: workID, MediaRef: "disc1:track1"})
	if err != nil {
		t.Fatalf("FindWorkPart: %v", err)
	}
	if part.Title.String != "Sesoge" || part.SortKey != "00010001" || part.RuntimeMs.Int64 != 284400 {
		t.Errorf("part = %+v, want the refined track fields", part)
	}

	byExternal, err := queries.FindPartsByExternalID(t.Context(), librarydb.FindPartsByExternalIDParams{
		Provider: "musicbrainz:recording", ExternalID: "04f5ec2b-3222-4ab9-82eb-989f27b4287b",
	})
	if err != nil {
		t.Fatalf("FindPartsByExternalID: %v", err)
	}
	if len(byExternal) != 1 || byExternal[0].ID != part.ID {
		t.Errorf("FindPartsByExternalID = %+v, want exactly the part just created", byExternal)
	}
	byCode, err := queries.FindPartsByExternalID(t.Context(), librarydb.FindPartsByExternalIDParams{Provider: "isrc", ExternalID: "XXA000000001"})
	if err != nil || len(byCode) != 1 || byCode[0].ID != part.ID {
		t.Errorf("by ISRC = %+v, %v; want the part", byCode, err)
	}
}

// A part enrichment resolves twice (the same recording refined again, or a second
// medium sharing a track number by mistake) must update in place, never duplicate
// -- resolvePart's find-before-create, mirroring resolveEdition/findOrCreateWork.
func TestRefineEdition_RefiningTheSamePartTwiceDoesNotDuplicateIt(t *testing.T) {
	opened, queries := newLibrary(t)
	identity := library.NewIdentity(opened)
	workID, editionID := createPlaceholderEdition(t, queries, identity, "rg-5", "release-5")

	part := library.PartIdentity{MediaRef: "disc1:track1", SortKey: "0001", Title: "Sesoge"}
	for range 2 {
		if err := identity.RefineEdition(t.Context(), firstSeen.Unix(), editionID, workID, nil, "", "",
			library.EditionRefinement{Kind: "official"}, []library.PartIdentity{part}); err != nil {
			t.Fatalf("RefineEdition: %v", err)
		}
	}

	parts, err := queries.ListWorkParts(t.Context(), workID)
	if err != nil {
		t.Fatalf("ListWorkParts: %v", err)
	}
	if len(parts) != 1 {
		t.Fatalf("ListWorkParts = %+v, want exactly one part after refining it twice", parts)
	}
}
