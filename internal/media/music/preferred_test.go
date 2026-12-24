package music_test

import (
	"context"
	"log/slog"
	"reflect"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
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

func (namedSource) Artist(context.Context, musicbrainz.Priority, string) (musicbrainz.Artist, error) {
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
	job := music.RecordingCreditsJob{
		Credits: library.NewRecordingCredits(env.search.library), Logger: slog.New(slog.DiscardHandler),
		Names: &music.NameFetch{Store: store, Source: namedSource{asked: &asked}, Clock: env.search.clock, Logger: slog.New(slog.DiscardHandler)},
		Roots: func(context.Context) ([]music.TagRoot, error) {
			return []music.TagRoot{{ID: commitDestRootID, Options: music.TagOptions{Names: settings.NamesEnglish, Classical: settings.ClassicalOff}}}, nil
		},
	}
	for range 2 {
		if err := job.Run(t.Context(), jobs.Job{}); err != nil {
			t.Fatal(err)
		}
	}
	names, err := store.Of(t.Context(), work.WorkID, settings.NamesEnglish)
	if want := (library.PreferredNames{Album: "Harbor Light"}); err != nil || asked != 1 || !reflect.DeepEqual(names, want) {
		t.Fatalf("names = %+v after %d requests, %v; want %+v after one", names, asked, err, want)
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
