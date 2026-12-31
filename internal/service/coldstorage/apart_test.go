package coldstorage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/instancelink"
	"github.com/makearr/Solarr/internal/platform/pathmatch"
)

// The peer looks beside its own copy, so one folder is found under any path or nesting, and copies are told apart.
func TestApart(t *testing.T) {
	disk := fsx.NewOS()
	base := t.TempDir()
	put := func(name string) {
		t.Helper()
		file, err := disk.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(file, "content"); err != nil {
			t.Fatal(err)
		}
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
	}
	for _, folder := range []string{"/data/media/films/Title", "/copy/films/Title"} {
		if err := disk.MkdirAll(base+folder, 0o755); err != nil {
			t.Fatal(err)
		}
		put(base + folder + "/film.mkv")
	}
	for link, to := range map[string]string{
		"/other": "/data/media/films", "/parent": "/data/media", "/child": "/data/media/films/Title",
		"/copy/linked.mkv": "/data/media/films/Title/film.mkv",
	} {
		if err := os.Symlink(base+to, base+link); err != nil {
			t.Fatal(err)
		}
	}
	mine := base + "/data/media/films/Title/film.mkv"
	for name, one := range map[string]struct {
		theirs   string
		readOnly bool
		fails    error
		want     ColdBusy
	}{
		"the same path":           {theirs: "/data/media/films/Title/film.mkv", want: KeptShared},
		"another path":            {theirs: "/other/Title/film.mkv", want: KeptShared},
		"their root is a parent":  {theirs: "/parent/films/Title/film.mkv", want: KeptShared},
		"their root is a child":   {theirs: "/child/film.mkv", want: KeptShared},
		"a link to our file":      {theirs: "/copy/linked.mkv", want: KeptShared},
		"a separate copy":         {theirs: "/copy/films/Title/film.mkv", want: ""},
		"we may not write":        {theirs: "/copy/films/Title/film.mkv", readOnly: true, want: KeptUnwritable},
		"the peer is away":        {fails: instancelink.ErrOffline, want: KeptOffline},
		"an older peer":           {fails: fmt.Errorf("proof: %w", instancelink.ErrNoFile), want: KeptNoAnswer},
		"the question went wrong": {fails: errors.New("cut"), want: KeptUnchecked},
	} {
		asked := Apart{
			Prover: pathmatch.Prover{FS: disk, Clock: clock.NewSystem()}, MayWrite: !one.readOnly,
			Look: func(_ context.Context, proof pathmatch.Proof) (bool, error) {
				if one.fails != nil {
					return false, one.fails
				}
				return pathmatch.Beside(disk, base+one.theirs, proof, func(time.Duration) {}), nil
			},
		}
		got, err := asked.Check(t.Context(), mine)
		if got != one.want || (err != nil) != (one.fails != nil) {
			t.Errorf("%s: %q, %v; want %q", name, got, err, one.want)
		}
		entries, err := disk.ReadDir(base + "/data/media/films/Title")
		if err != nil || len(entries) != 1 {
			t.Errorf("%s: left beside the file: %v %v", name, entries, err)
		}
	}
}
