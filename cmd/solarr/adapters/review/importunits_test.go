package review_test

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/makearr/Solarr/cmd/solarr/adapters/review"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/storetest"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/migrations"
)

// Units that are single files in the source folder itself carry their file name, so a page can tell them apart.
func TestListImportUnits_AOneFileUnitInTheSourceFolderCarriesItsFileName(t *testing.T) {
	directory := t.TempDir()
	opened, err := storetest.Open(t, clock.NewFakeAtEpoch(), store.Config{
		Name: "library", Path: filepath.Join(directory, "library.db"), Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = opened.Close() })
	owner, err := migrations.Library()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(directory, "backups"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(t.Context(), opened, filepath.Join(directory, "backups"), owner); err != nil {
		t.Fatal(err)
	}
	sessions := library.NewImportSessions(opened)
	sessionID, err := sessions.Create(t.Context(), library.NewSession{SourcePath: "/downloads/x", Origin: "manual", StartedAt: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sessions.AddUnits(t.Context(), sessionID, []library.NewUnit{
		{RelPath: "", Shape: "SINGLE", FileCount: 1, Bytes: 5, EvidenceJSON: "{}", Media: []library.UnitMedia{{RelPath: "First.Film.1999.mkv", SizeBytes: 5}}},
		{RelPath: "", Shape: "SINGLE", FileCount: 1, Bytes: 6, EvidenceJSON: "{}", Media: []library.UnitMedia{{RelPath: "Second.Film.2001.mkv", SizeBytes: 6}}},
		{RelPath: "Album", Shape: "SET", FileCount: 2, Bytes: 9, EvidenceJSON: "{}"},
	}); err != nil {
		t.Fatal(err)
	}

	rows, err := review.ImportSessions{Sessions: sessions}.ListImportUnits(t.Context(), sessionID, "", 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, row := range rows {
		got = append(got, row.RelPath+"|"+row.FileName)
	}
	want := []string{"|First.Film.1999.mkv", "|Second.Film.2001.mkv", "Album|"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Errorf("units = %q, want %q", got, want)
	}
}
