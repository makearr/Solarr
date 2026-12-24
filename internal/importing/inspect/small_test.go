package inspect_test

import (
	"testing"

	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// A small video reaches the importer, marked, instead of being set aside before anything knows its length.
func TestRun_KeepsASmallVideoAndMarksIt(t *testing.T) {
	fsys := fsx.NewMem(clock.NewFakeAtEpoch())
	if err := fsys.MkdirAll("/d/Clip", 0o755); err != nil {
		t.Fatal(err)
	}
	for name, size := range map[string]int{"/d/Clip/clip.mkv": 100 << 10, "/d/Clip/01.flac": 100 << 10} {
		file, err := fsys.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = file.Write(make([]byte, size))
		_ = file.Close()
	}
	units, err := inspect.Run(t.Context(), fsys, "/d", inspect.Options{})
	if err != nil {
		t.Fatal(err)
	}
	marked := map[string]bool{}
	for _, unit := range units.Units {
		for _, file := range unit.Media {
			marked[file.RelPath] = file.Small
		}
	}
	if small, found := marked["Clip/clip.mkv"]; !found || !small || marked["Clip/01.flac"] {
		t.Errorf("media = %v, want the clip marked small and the track not", marked)
	}
}
