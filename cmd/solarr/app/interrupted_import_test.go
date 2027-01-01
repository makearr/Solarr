package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/moving/mover"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// The next start takes back what a stopped import placed, once the library's disk is there; a library restored from a
// backup does nothing by its old journal.
func TestStart_TakesBackAnInterruptedImport(t *testing.T) {
	for name, test := range map[string]struct {
		restored           []store.RecoveryReport
		offline, takenBack bool
	}{
		"started again":          {takenBack: true},
		"the disk is away":       {offline: true},
		"restored from a backup": {restored: []store.RecoveryReport{{Database: "library", Recovered: true, From: "library-1.db"}}},
		"another one restored":   {restored: []store.RecoveryReport{{Database: "jobs", Recovered: true, From: "jobs-1.db"}}, takenBack: true},
		"salvaged":               {restored: []store.RecoveryReport{{Database: "library", Recovered: true, From: salvagedFrom}}, takenBack: true},
	} {
		t.Run(name, func(t *testing.T) {
			p := newGoldenServer(t).process
			download, root := filepath.Join(t.TempDir(), "01.flac"), t.TempDir()
			for _, file := range []string{download, filepath.Join(root, "another.flac")} {
				if err := os.WriteFile(file, []byte("bytes"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			folder, err := p.cache.CreateRootFolder(t.Context(), root, "Music")
			if err != nil {
				t.Fatal(err)
			}
			ctx, _, err := p.newPlacingJournal().Begin(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			placed := filepath.Join(root, "01.flac")
			if _, err := mover.PlaceOneOnDisk(ctx, p.fsys, download, placed, 5, []mover.PlaceMethod{mover.PlaceMove}); err != nil {
				t.Fatal(err)
			}
			files, _, err := library.NewPlacings(p.library).List(t.Context())
			if err != nil || len(files) != 1 || files[0].RootFolderID != folder.ID {
				t.Fatalf("journal = %+v, %v; want the file in root %d", files, err, folder.ID)
			}
			if err := p.cache.SetRootFolderOnline(t.Context(), folder.ID, !test.offline); err != nil {
				t.Fatal(err)
			}
			if err := p.reconcileRestore(t.Context(), clock.NewSystem(), test.restored); err != nil {
				t.Fatal(err)
			}
			p.takeBackInterruptedImports(t.Context())
			_, missing := os.Stat(placed)
			_, notBack := os.Stat(download)
			if (missing != nil) != test.takenBack || (notBack == nil) != test.takenBack {
				t.Errorf("in the library: %v, in the download: %v; want it taken back: %v", missing, notBack, test.takenBack)
			}
		})
	}
}

// The import job and every placing by hand share the one journal, or each would take back what the other is placing.
func TestStart_OneJournalForEveryImport(t *testing.T) {
	p := newGoldenServer(t).process
	if p.placings == nil || p.importConfig().Journal != p.placings {
		t.Errorf("journals = %p and %p", p.placings, p.importConfig().Journal)
	}
}
