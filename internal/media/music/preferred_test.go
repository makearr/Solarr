package music_test

import (
	"context"
	"log/slog"
	"reflect"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
	"github.com/makearr/Solarr/internal/moving/renamejob"
)

type namedSource struct{ asked *int }

func (n namedSource) Releases(context.Context, musicbrainz.Priority, string) ([]musicbrainz.Release, error) {
	*n.asked++
	return []musicbrainz.Release{{MBID: "p", Title: "Harbor Light", Status: "pseudo-release", Language: "eng", Script: "Latn"}}, nil
}

func (namedSource) Artist(_ context.Context, _ musicbrainz.Priority, mbid string) (musicbrainz.Artist, error) {
	if mbid != "mb-singer" {
		return musicbrainz.Artist{Name: "Name of " + mbid, Localised: []musicbrainz.LocalisedName{{Name: "English " + mbid, Locale: "en"}}}, nil
	}
	return musicbrainz.Artist{Name: "Gasshodan", Localised: []musicbrainz.LocalisedName{{Name: "Harbour Choir", Locale: "en"}}}, nil
}

// The names are asked once, and then lead in the path of a later import and in the rename preview; the album keeps its own.
func TestPreferredNames_AskedOnceAndUsedInNaming(t *testing.T) {
	env := newUpgradeEnv(t, 192)
	identity := library.NewIdentity(env.search.library)
	work, found, err := identity.KnownWork(t.Context(), music.ProviderReleaseGroup, upgradeReleaseGroup)
	if err != nil || !found {
		t.Fatal(err)
	}
	store, asked := library.NewNamesStore(env.search.library), 0
	credited := library.NewPeople(env.search.library)
	singer, err := credited.ResolvePerson(t.Context(), env.search.clock.Now(), library.PersonLink{
		Provider: music.ProviderArtist, ExternalID: "mb-singer", Person: library.PersonIdentity{Name: "Gasshodan"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := credited.AddCredit(t.Context(), work.WorkID, singer, "artist", 1); err != nil {
		t.Fatal(err)
	}
	for externalID, inLibrary := range map[string]bool{"mb-wanted": true, "mb-elsewhere": false} {
		albums, err := identity.ResolveWorks(t.Context(), env.search.clock.Now(), []library.WorkLink{{
			Provider: music.ProviderReleaseGroup, ExternalID: "album-" + externalID, Confidence: 1,
			Work: library.WorkIdentity{MediaType: string(music.MediaType), CanonicalTitle: "Album of " + externalID, SortTitle: "album of " + externalID},
		}})
		if err != nil {
			t.Fatal(err)
		}
		person, err := credited.ResolvePerson(t.Context(), env.search.clock.Now(), library.PersonLink{
			Provider: music.ProviderArtist, ExternalID: externalID, Person: library.PersonIdentity{Name: "Name of " + externalID},
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := credited.AddCredit(t.Context(), albums[0], person, "artist", 1); err != nil {
			t.Fatal(err)
		}
		if !inLibrary {
			continue
		}
		if _, err := library.NewDesired(env.search.library).EnsureAlbumItem(t.Context(), library.AlbumRequest{
			WorkID: albums[0], CategoryID: env.item.CategoryID, ProfileID: env.item.ProfileID,
		}); err != nil {
			t.Fatal(err)
		}
	}
	job := music.RecordingCreditsJob{
		Credits: library.NewRecordingCredits(env.search.library), Logger: slog.New(slog.DiscardHandler),
		Names: &music.NameFetch{Store: store, Source: namedSource{asked: &asked}, Clock: env.search.clock, Logger: slog.New(slog.DiscardHandler),
			Libraries: func() []music.LibraryNames {
				return []music.LibraryNames{{CategoryID: env.item.CategoryID, Style: settings.NamesEnglish}}
			}},
		Roots: func(context.Context) ([]music.TagRoot, error) {
			return []music.TagRoot{{ID: commitDestRootID, Options: music.TagOptions{Names: settings.NamesEnglish, Classical: settings.ClassicalOff}}}, nil
		},
	}
	for range 2 {
		if err := job.Run(t.Context(), jobs.Job{}); err != nil {
			t.Fatal(err)
		}
	}
	// An artist whose album is only wanted is shown in the style too; one of no library of it is not asked.
	for externalID, want := range map[string]string{"mb-wanted": "English mb-wanted", "mb-elsewhere": ""} {
		person, err := credited.ResolvePerson(t.Context(), env.search.clock.Now(), library.PersonLink{
			Provider: music.ProviderArtist, ExternalID: externalID, Person: library.PersonIdentity{Name: "Name of " + externalID},
		})
		if err != nil {
			t.Fatal(err)
		}
		if got, err := librarydb.New(env.search.library.Read()).GetPerson(t.Context(), person); err != nil || got.ShownName.String != want {
			t.Errorf("%s shown as %q, %v; want %q", externalID, got.ShownName.String, err, want)
		}
	}
	names, err := store.Of(t.Context(), work.WorkID, settings.NamesEnglish)
	if want := (library.PreferredNames{Album: "Harbor Light", Artist: "Harbour Choir"}); err != nil || asked != 1 || !reflect.DeepEqual(names, want) {
		t.Fatalf("names = %+v after %d requests, %v; want %+v after one", names, asked, err, want)
	}

	// The artist is listed, sorted and shown under the style's name, their own name still being the one worked with.
	people := library.NewPeople(env.search.library)
	listed := func(search string) []string {
		t.Helper()
		page, err := people.List(t.Context(), library.PeopleFilter{NameContains: search}, library.PeopleCursor{}, 10)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, person := range page {
			names = append(names, person.Name+"/"+person.SortName)
		}
		return names
	}
	shown := []string{"Harbour Choir/Harbour Choir"}
	for _, search := range []string{"gasshodan", "harbour ch"} {
		if got := listed(search); !reflect.DeepEqual(got, shown) {
			t.Fatalf("searched for %q = %v, want %v", search, got, shown)
		}
	}
	// A refresh from the provider changes nothing that is shown.
	if err := people.BackfillDetails(t.Context(), singer, library.PersonIdentity{Name: "Gasshodan", Aliases: []string{"Gasshodan"}}); err != nil {
		t.Fatal(err)
	}
	stored, err := librarydb.New(env.search.library.Read()).GetPerson(t.Context(), singer)
	if err != nil || stored.Name != "Gasshodan" || stored.SortName != "Gasshodan" || stored.ShownName.String != "Harbour Choir" {
		t.Errorf("stored = %q/%q shown %q, %v", stored.Name, stored.SortName, stored.ShownName.String, err)
	}
	if err := store.ShowOriginal(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := listed("gasshodan"); !reflect.DeepEqual(got, []string{"Gasshodan/Gasshodan"}) {
		t.Errorf("back to original names = %v", got)
	}
	if err := store.Show(t.Context(), settings.NamesEnglish); err != nil {
		t.Fatal(err)
	}
	// A name typed by hand is what is shown from then on.
	if err := librarydb.New(env.search.library.WriteDB()).RenamePersonByHand(t.Context(), librarydb.RenamePersonByHandParams{Name: "The Choir", ID: singer}); err != nil {
		t.Fatal(err)
	}
	if err := store.Show(t.Context(), settings.NamesEnglish); err != nil {
		t.Fatal(err)
	}
	if got := listed("Choir"); !reflect.DeepEqual(got, []string{"The Choir/The Choir"}) {
		t.Errorf("renamed by hand = %v", got)
	}

	category := env.categories[env.item.CategoryID]
	category.FileManagement = settings.DefaultFileManagement
	category.FileManagement.Tagging.Names = settings.NamesEnglish
	env.categories[env.item.CategoryID] = category
	placed, err := env.commit(t, "better", []arrival{{track: 1, codec: "flac", kbps: 900}})
	if err != nil {
		t.Fatal(err)
	}
	if rel := env.relPathOf(t, placed.MediaObjectIDs[0]); !strings.Contains(rel, "Harbor Light") {
		t.Errorf("placed as %q, want the preferred album name", rel)
	}

	held := env.owned[2]
	named, err := music.RenameConfig{Works: library.NewWorks(env.search.library), Names: store}.NameFiles(t.Context(), category, work.WorkID,
		[]renamejob.File{{MediaObjectID: 1, RelPath: held, MediaRefs: []string{"disc1:track2"}}})
	if err != nil || len(named) != 1 || !strings.Contains(named[0].RelPath, "Harbor Light") {
		t.Errorf("rename preview = %+v, %v", named, err)
	}
	detail, err := library.NewWorks(env.search.library).Detail(t.Context(), work.WorkID)
	if err != nil || detail.Work.CanonicalTitle != "Pale Harbour" {
		t.Errorf("work = %q, %v; want its own title kept", detail.Work.CanonicalTitle, err)
	}
}
