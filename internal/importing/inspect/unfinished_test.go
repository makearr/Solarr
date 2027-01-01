package inspect_test

import (
	"path"
	"testing"

	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

func TestAnUnfinishedFileHoldsTheEntry(t *testing.T) {
	fsys := fsx.NewMem(clock.NewFakeAtEpoch())
	for _, name := range []string{"/d/done/a.cbz", "/d/half/a.cbz", "/d/half/sub/b.cbz.!qB", "/d/control/a.bin.aria2", "/d/volumes/a.part01.rar", "/d/loose.mkv.part"} {
		if err := fsys.MkdirAll(path.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		file, err := fsys.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_ = file.Close()
	}
	for source, want := range map[string]string{"/d/done": "", "/d/half": "b.cbz.!qB", "/d/control": "a.bin.aria2", "/d/volumes": "", "/d/loose.mkv.part": "loose.mkv.part"} {
		if got := inspect.UnfinishedIn(fsys, source, 100); got != want {
			t.Errorf("%s: %q, want %q", source, got, want)
		}
	}
}
