package placer_test

import (
	"testing"

	"github.com/makearr/Solarr/internal/importing/placer"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

func TestAFreeNameIsFoundBesideTheFileAndItsEarlierUpgrades(t *testing.T) {
	fsys := fsx.NewMem(clock.NewFakeAtEpoch())
	if err := fsys.MkdirAll("/library/show", 0o755); err != nil {
		t.Fatal(err)
	}
	p := placer.New(placer.Config{FS: fsys})
	for _, want := range []string{"show/e.mkv", "show/e [upgrade].mkv", "show/e [upgrade 2].mkv", "show/e [upgrade 3].mkv"} {
		got := p.FreeName("/library", "show/e.mkv")
		if got != want {
			t.Fatalf("free name = %q, want %q", got, want)
		}
		file, err := fsys.Create("/library/" + got)
		if err != nil {
			t.Fatal(err)
		}
		_ = file.Close()
	}
}
