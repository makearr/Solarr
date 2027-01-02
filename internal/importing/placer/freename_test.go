package placer_test

import (
	"path"
	"testing"

	"github.com/makearr/Solarr/internal/importing/placer"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

func TestAFreeNameIsFoundBesideTheFileAndItsEarlierNumbers(t *testing.T) {
	fsys := fsx.NewMem(clock.NewFakeAtEpoch())
	if err := fsys.MkdirAll("/library/show", 0o755); err != nil {
		t.Fatal(err)
	}
	p := placer.New(placer.Config{FS: fsys})
	for _, want := range []string{"show/e.mkv", "show/e (1).mkv", "show/e (2).mkv", "show/e (3).mkv"} {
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

// Other content at the name gives a number; the same content keeps the name, and placing then refuses it as there.
func TestAnArrivingFileIsNumberedOnlyBesideOtherContent(t *testing.T) {
	fsys := fsx.NewMem(clock.NewFakeAtEpoch())
	for name, content := range map[string]string{"/in/e.mkv": "arriving", "/library/show/e.mkv": "kept one", "/library/show/f.mkv": "arriving"} {
		if err := fsys.MkdirAll(path.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		file, err := fsys.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
		_ = file.Close()
	}
	p := placer.New(placer.Config{FS: fsys})
	for rel, want := range map[string]string{"show/e.mkv": "show/e (1).mkv", "show/f.mkv": "show/f.mkv", "show/g.mkv": "show/g.mkv"} {
		got, err := p.Destination(t.Context(), "/library", rel, "/in/e.mkv", 8)
		if err != nil || got != want {
			t.Errorf("Destination(%q) = %q, %v, want %q", rel, got, err, want)
		}
	}
}
