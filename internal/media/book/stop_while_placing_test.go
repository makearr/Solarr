package book

import (
	"log/slog"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/importing/journal/journaltest"
	"github.com/makearr/Solarr/internal/importing/placer"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

func stoppedBook(format Format, shows *ShowCache, categories interface {
	Categories
	works.Categories
}, extras ...string) func(testing.TB, journaltest.World) batch.Importer {
	return func(_ testing.TB, world journaltest.World) batch.Importer {
		identity := library.NewIdentity(world.Store)
		service := Service{
			Format: format, OpenLibrary: &fakeOpenLibrary{}, Shows: shows, Series: library.NewSeries(world.Store), Reader: library.NewSeriesReader(world.Store),
			Desired: library.NewDesired(world.Store), Franchises: library.NewFranchises(world.Store), Exclusions: library.NewExclusions(world.Store),
			Identity: identity, Clock: world.Clock, Logger: slog.New(slog.DiscardHandler), PriorityFor: func(int64) []string { return []string{"openlibrary"} },
		}
		resolver := Resolver{Service: service, Categories: categories, DefaultProfileID: 1}
		return NewImporter(ImporterConfig{
			ImportDeps: works.ImportDeps{
				FS: world.FS, Physical: library.NewPhysical(world.Store), Series: service.Series, Reader: service.Reader, Identity: identity,
				Desired: service.Desired, Categories: categories, Clock: world.Clock, ExtraFiles: func(int64) []string { return extras },
				Placer: placer.New(placer.Config{
					FS: world.FS, Roots: journaltest.Roots{}, Affinity: journaltest.Affinity{}, Identity: identity, Clock: world.Clock, TransferLadder: world.Ladder,
				}),
			},
			Resolver: resolver, Matcher: Matcher{Resolver: resolver, FS: world.FS, Tags: sameTags{tags: mediatool.Tags{"album": "The Lantern Keeper", "artist": "Mara Quell"}}},
		})
	}
}

// An ebook stopped at any step of its import is placed, and reverted, like one never stopped.
func TestImport_AnEbookStoppedWhilePlacing(t *testing.T) {
	const name = "Mara Quell - The Lantern Keeper"
	journaltest.Run(t, journaltest.Pipeline{
		MediaType: Ebook.MediaType, Folder: name, Placed: 2, Importer: stoppedBook(Ebook, nil, rollbackCategories{}, "opf"),
		Files: map[string]string{name + ".epub": "the book", name + ".opf": "the record"},
	})
}

// An audiobook's parts stopped at any step of their import are placed, and reverted, like ones never stopped.
func TestImport_AnAudiobookStoppedWhilePlacing(t *testing.T) {
	journaltest.Run(t, journaltest.Pipeline{
		MediaType: Audiobook.MediaType, FloorBytes: int(Audiobook.SizeFloorBytes), Folder: "Mara Quell - The Lantern Keeper", Placed: 2, Importer: stoppedBook(Audiobook, nil, rollbackCategories{}),
		Files: map[string]string{"01.m4b": "the first part", "02.m4b": "the second part"},
	})
}

// A show's episodes stopped at any step of their import are placed, and reverted, like ones never stopped.
func TestImport_AShowStoppedWhilePlacing(t *testing.T) {
	const folder, episode = "Daily Lantern", "Solo Episode 2024-06-01.mp3"
	importer := stoppedBook(Audiobook, &ShowCache{Source: authoredFeed{}}, newsImportCategories{})
	journaltest.Run(t, journaltest.Pipeline{
		MediaType: Audiobook.MediaType, FloorBytes: int(Audiobook.SizeFloorBytes), Folder: folder, Placed: 1, Importer: importer,
		Files: map[string]string{episode: "the episode"},
		// Naming a show adds it, ahead of any placing.
		Prepare: func(t testing.TB, world journaltest.World) {
			unit := inspect.Unit{Directory: folder, Media: []inspect.File{{RelPath: folder + "/" + episode, SizeBytes: Audiobook.SizeFloorBytes, Class: inspect.ClassMedia}}}
			importer(t, world).MatchUnits(t.Context(), batch.MatchRequest{CategoryID: journaltest.CategoryID, SourcePath: journaltest.SourceRoot, Units: []inspect.Unit{unit}})
		},
	})
}
