package pathmatch_test

import (
	"crypto/sha256"
	"fmt"
	"io"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/pathmatch"
)

func hash(fsys fsx.FS, name string, _ int64) (string, error) {
	file, err := fsys.Open(name)
	if err != nil {
		return "", err
	}
	defer func() { _ = file.Close() }()
	content, err := io.ReadAll(file)
	return fmt.Sprintf("%x", sha256.Sum256(content)), err
}

func write(t *testing.T, fsys *fsx.Mem, name, content string) {
	t.Helper()
	dir := name[:max(1, len(name)-len(name[lastSlash(name):]))]
	if err := fsys.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	file, err := fsys.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(file, content); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}

func lastSlash(name string) int {
	for i := len(name) - 1; i >= 0; i-- {
		if name[i] == '/' {
			return i
		}
	}
	return 0
}

var names = []string{"Alpha/a.mkv", "Beta/b.mkv", "Gamma/c.mkv", "Delta/d.mkv", "Epsilon/e.mkv"}

func sample(t *testing.T, fsys *fsx.Mem, root string) pathmatch.RootSample {
	t.Helper()
	out := pathmatch.RootSample{RootFolderID: 1, Path: root}
	for _, name := range names {
		write(t, fsys, root+"/"+name, "content of "+name)
		info, err := fsys.Stat(root + "/" + name)
		if err != nil {
			t.Fatal(err)
		}
		sum, err := hash(fsys, root+"/"+name, info.Size)
		if err != nil {
			t.Fatal(err)
		}
		out.Samples = append(out.Samples, pathmatch.Sample{RelPath: name, SizeBytes: info.Size, QuickHash: sum})
	}
	return out
}

func TestMatch(t *testing.T) {
	copyOf := func(fsys *fsx.Mem, to string, skip ...string) {
		for _, name := range names {
			if !slices.Contains(skip, name) {
				write(t, fsys, to+"/"+name, "content of "+name)
			}
		}
	}
	for name, check := range map[string]struct {
		set        func(*fsx.Mem)
		candidates []string
		want       pathmatch.Finding
	}{
		"same path":        {func(f *fsx.Mem) { copyOf(f, "/media/films") }, []string{"/media/films"}, pathmatch.Finding{State: pathmatch.Mapped, Path: "/media/films"}},
		"another mount":    {func(f *fsx.Mem) { copyOf(f, "/mnt/net/films") }, []string{"/media/films", "/mnt/net/films"}, pathmatch.Finding{State: pathmatch.Mapped, Path: "/mnt/net/films"}},
		"one of five gone": {func(f *fsx.Mem) { copyOf(f, "/other", "Alpha/a.mkv") }, []string{"/other"}, pathmatch.Finding{State: pathmatch.Mapped, Path: "/other"}},
		"two of five gone": {func(f *fsx.Mem) { copyOf(f, "/other", "Beta/b.mkv", "Gamma/c.mkv") }, []string{"/other"}, pathmatch.Finding{State: pathmatch.Unmapped}},
		"the same path, other content": {func(f *fsx.Mem) {
			for _, one := range names {
				write(t, f, "/media/films/"+one, "CONTENT OF "+one)
			}
		}, []string{"/media/films"}, pathmatch.Finding{State: pathmatch.Unmapped}},
		"two copies, the same path wins":       {func(f *fsx.Mem) { copyOf(f, "/a"); copyOf(f, "/media/films") }, []string{"/a", "/media/films"}, pathmatch.Finding{State: pathmatch.Mapped, Path: "/media/films", Ambiguous: true}},
		"two copies, nothing tells them apart": {func(f *fsx.Mem) { copyOf(f, "/long/folder"); copyOf(f, "/b") }, []string{"/long/folder", "/b"}, pathmatch.Finding{State: pathmatch.Unknown, Ambiguous: true}},
		"a library and its backup":             {func(f *fsx.Mem) { copyOf(f, "/mnt/media/films"); copyOf(f, "/backup/media/films") }, []string{"/mnt/media/films", "/backup/media/films"}, pathmatch.Finding{State: pathmatch.Unknown, Ambiguous: true}},
		"two copies, the one named alike wins": {func(f *fsx.Mem) { copyOf(f, "/n/films"); copyOf(f, "/net/media/films") }, []string{"/n/films", "/net/media/films"}, pathmatch.Finding{State: pathmatch.Mapped, Path: "/net/media/films", Ambiguous: true}},
		"nothing there":                        {func(*fsx.Mem) {}, []string{"/media/films"}, pathmatch.Finding{State: pathmatch.Unmapped}},
	} {
		origin := fsx.NewMem(clock.NewFakeAtEpoch())
		root := sample(t, origin, "/media/films")
		here := fsx.NewMem(clock.NewFakeAtEpoch())
		check.set(here)
		if got := pathmatch.Match(here, hash, root, check.candidates, nil); got != check.want {
			t.Errorf("%s: %+v, want %+v", name, got, check.want)
		}
	}
}

func TestMatch_AnEmptyRootIsNeverMapped(t *testing.T) {
	fsys := fsx.NewMem(clock.NewFakeAtEpoch())
	if got := pathmatch.Match(fsys, hash, pathmatch.RootSample{Path: "/media"}, []string{"/media"}, nil); got.State != pathmatch.Unknown || got.Path != "" {
		t.Errorf("empty root = %+v", got)
	}
}

const mountTable = `21 1 0:20 / / rw - overlay overlay rw
22 21 0:21 / /proc rw - proc proc rw
23 21 0:22 / /tmp rw - tmpfs tmpfs rw
24 21 8:1 / /mnt/disk\040one rw - ext4 /dev/sda1 rw
25 21 0:30 / /mnt/share rw - nfs4 nas:/media rw
`

// The identical path, mounted folders and two levels below them are looked into; system mounts are not.
func TestCandidatesAndLocal(t *testing.T) {
	fsys := fsx.NewMem(clock.NewFakeAtEpoch())
	write(t, fsys, "/proc/self/mountinfo", mountTable)
	write(t, fsys, "/mnt/share/a/b/c/file", "x")
	write(t, fsys, "/mnt/disk one/kept/file", "x")
	got, err := pathmatch.Candidates(fsys, "/media/films/", []string{"/named"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"/media/films", "/named", "/mnt/disk one", "/mnt/share", "/mnt/disk one/kept", "/mnt/share/a", "/mnt/share/a/b"}
	if !slices.Equal(got, want) {
		t.Errorf("candidates = %q, want %q", got, want)
	}
	mounts, err := pathmatch.Mounts(fsys)
	if err != nil {
		t.Fatal(err)
	}
	if !pathmatch.Local(mounts, "/mnt/disk one/kept") || pathmatch.Local(mounts, "/mnt/share/a") || !pathmatch.Local(mounts, "/var") {
		t.Errorf("local: disk %t share %t root %t", pathmatch.Local(mounts, "/mnt/disk one/kept"), pathmatch.Local(mounts, "/mnt/share/a"), pathmatch.Local(mounts, "/var"))
	}
}

func TestWritable(t *testing.T) {
	fsys := fsx.NewMem(clock.NewFakeAtEpoch())
	write(t, fsys, "/root/file", "x")
	if !pathmatch.Writable(fsys, "/root", "recycle-bin") {
		t.Error("a writable root was refused")
	}
	if entries, err := fsys.ReadDir("/root/recycle-bin"); err != nil || len(entries) != 0 {
		t.Errorf("probe left behind: %v %v", entries, err)
	}
	fsys.SetWriteDenied("/root/recycle-bin", true)
	if pathmatch.Writable(fsys, "/root", "recycle-bin") {
		t.Error("a denied root was taken for writable")
	}
}
