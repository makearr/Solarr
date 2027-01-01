package journal_test

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/moving/mover"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// perFileLimit is what journalling one file may add to placing it, on a local disk.
const perFileLimit = 3 * time.Millisecond

// Journalling costs one small write and a read of the file's ends, whatever the file weighs.
func TestADR28_JournallingAFile(t *testing.T) {
	if os.Getenv("SOLARR_BENCH") == "" {
		t.Skip("timing measurement: run make bench, or set SOLARR_BENCH=1")
	}
	const files = 2000
	directory := t.TempDir()
	content := make([]byte, 200<<10)
	for _, folder := range []string{"downloads", "library"} {
		if err := os.Mkdir(filepath.Join(directory, folder), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for i := range files {
		if err := os.WriteFile(filepath.Join(directory, "downloads", fmt.Sprint(i)), content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	_, placings := onDisk(t, directory)
	ctx, run, err := placings.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	link := []mover.PlaceMethod{mover.PlaceHardlink}
	var spent [2]time.Duration
	for way, under := range []struct {
		prefix    string
		journaled bool
	}{{"plain", false}, {"journalled", true}} {
		started := time.Now()
		for i := range files {
			placing := t.Context()
			if under.journaled {
				placing = ctx
			}
			if _, err := mover.PlaceOneOnDisk(placing, fsx.NewOS(), filepath.Join(directory, "downloads", fmt.Sprint(i)),
				filepath.Join(directory, "library", under.prefix, fmt.Sprint(i)), int64(len(content)), link); err != nil {
				t.Fatal(err)
			}
		}
		spent[way] = time.Since(started)
	}
	started := time.Now()
	run.End(t.Context())
	added := (spent[1] - spent[0]) / files
	t.Logf("hardlink %s a file, journalled %s: %s added; taking %d back %s", spent[0]/files, spent[1]/files, added, files, time.Since(started))
	if added > perFileLimit {
		t.Errorf("the journal adds %s a file, over %s", added, perFileLimit)
	}
}
