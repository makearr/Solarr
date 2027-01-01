package journal_test

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/storetest"
	"github.com/makearr/Solarr/internal/importing/journal"
	"github.com/makearr/Solarr/internal/moving/mover"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// killedIn names the folder the process to be killed works in.
const killedIn = "SOLARR_TEST_KILLED_IN"

const killedFiles = 400

func onDisk(t *testing.T, directory string) (*store.Store, *journal.Journal) {
	t.Helper()
	opened, err := storetest.Open(t, clock.NewSystem(), store.Config{
		Name: "library", Path: filepath.Join(directory, "library.db"), Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = opened.Close() })
	return opened, journal.New(journal.Config{
		FS: fsx.NewOS(), Placings: library.NewPlacings(opened), Clock: clock.NewSystem(), Logger: slog.New(slog.DiscardHandler),
		Roots:     func() []journal.Root { return []journal.Root{{ID: 9, Path: filepath.Join(directory, "library")}} },
		Reachable: func(context.Context, int64) bool { return true },
	})
}

// TestKilledWhilePlacing is the process the next test kills; on its own it does nothing.
func TestKilledWhilePlacing(t *testing.T) {
	directory := os.Getenv(killedIn)
	if directory == "" {
		t.Skip("run by TestRecover_AfterAKill")
	}
	_, placings := onDisk(t, directory)
	ctx, _, err := placings.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for i := range killedFiles {
		name := fmt.Sprintf("%03d.flac", i)
		if _, err := mover.PlaceOneOnDisk(ctx, fsx.NewOS(), filepath.Join(directory, "downloads", name), filepath.Join(directory, "library", name),
			int64(len(name)), []mover.PlaceMethod{mover.PlaceMove}); err != nil {
			t.Fatal(err)
		}
	}
	select {}
}

// A process killed while it moves files, on a real disk with a real database: the next one brings every file back.
func TestRecover_AfterAKill(t *testing.T) {
	directory := t.TempDir()
	for _, folder := range []string{"downloads", "library"} {
		if err := os.Mkdir(filepath.Join(directory, folder), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for i := range killedFiles {
		name := fmt.Sprintf("%03d.flac", i)
		if err := os.WriteFile(filepath.Join(directory, "downloads", name), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	storetest.Seed(t, "library", filepath.Join(directory, "library.db"))
	process := exec.Command(os.Args[0], "-test.run=^TestKilledWhilePlacing$")
	process.Env = append(os.Environ(), killedIn+"="+directory)
	if err := process.Start(); err != nil {
		t.Fatal(err)
	}
	moved := func() int {
		entries, err := os.ReadDir(filepath.Join(directory, "library"))
		if err != nil {
			t.Fatal(err)
		}
		return len(entries)
	}
	deadline := time.Now().Add(time.Minute)
	for moved() < killedFiles/8 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if err := process.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = process.Wait()
	before := moved()
	if before < killedFiles/8 {
		t.Fatalf("%d files were moved before the kill, want at least %d", before, killedFiles/8)
	}

	opened, placings := onDisk(t, directory)
	if err := placings.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	for i := range killedFiles {
		name := fmt.Sprintf("%03d.flac", i)
		if content, err := os.ReadFile(filepath.Join(directory, "downloads", name)); err != nil || string(content) != name {
			t.Errorf("%s = %q, %v; want it back", name, content, err)
		}
	}
	files, _, err := library.NewPlacings(opened).List(t.Context())
	if err != nil || len(files) != 0 || moved() != 0 {
		t.Errorf("%d files still in the library, journal %+v, %v", moved(), files, err)
	}
	t.Logf("%d of %d files had been moved", before, killedFiles)
}
