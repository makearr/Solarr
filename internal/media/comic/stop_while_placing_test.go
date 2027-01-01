package comic

import (
	"archive/zip"
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/journal/journaltest"
	"github.com/makearr/Solarr/internal/importing/placer"
	"github.com/makearr/Solarr/internal/media/works"
)

type comicLibrary struct{}

func (comicLibrary) Category(id int64) (settings.Category, bool) {
	return settings.Category{ID: id, MediaType: MediaType, Kind: KindComics}, true
}
func (comicLibrary) ProfileFor(_ settings.Category, fallback int64) int64 { return fallback }

// issueFile is a readable comic archive of one page.
func issueFile(t *testing.T, page string) string {
	t.Helper()
	var packed bytes.Buffer
	archive := zip.NewWriter(&packed)
	writer, err := archive.CreateHeader(&zip.FileHeader{Name: "001.jpg", Method: zip.Store})
	if err == nil {
		_, err = writer.Write([]byte(strings.Repeat(page, 10_000)))
	}
	if err := errors.Join(err, archive.Close()); err != nil {
		t.Fatal(err)
	}
	return packed.String()
}

// Two issues stopped at any step of their import are placed, and reverted, like ones never stopped.
func TestImport_StoppedWhilePlacing(t *testing.T) {
	journaltest.Run(t, journaltest.Pipeline{
		MediaType: MediaType, Folder: "Lantern Wardens (2019)", Placed: 2,
		Files: map[string]string{"Lantern Wardens 001 (2019).cbz": issueFile(t, "the first"), "Lantern Wardens 002 (2019).cbz": issueFile(t, "the second")},
		Importer: func(_ testing.TB, world journaltest.World) batch.Importer {
			service := serviceOn(world.Store, Sources{ComicVine: fakeComicVine{issues: lanternIssues}})
			service.Clock = world.Clock
			identity := library.NewIdentity(world.Store)
			return NewImporter(ImporterConfig{
				ImportDeps: works.ImportDeps{
					FS: world.FS, Physical: library.NewPhysical(world.Store), Series: service.Series, Reader: service.Reader, Identity: identity,
					Desired: service.Desired, Categories: comicLibrary{}, Clock: world.Clock,
					Placer: placer.New(placer.Config{
						FS: world.FS, Roots: journaltest.Roots{}, Affinity: journaltest.Affinity{}, Identity: identity, Clock: world.Clock, TransferLadder: world.Ladder,
					}),
				},
				Resolver: Resolver{Service: service, Categories: comicLibrary{}, DefaultProfileID: 1},
			})
		},
	})
}
