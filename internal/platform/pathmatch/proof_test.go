package pathmatch_test

import (
	"io"
	"os"
	"path"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/pathmatch"
)

// onDisk makes a library of the sample files in dir.
func onDisk(t *testing.T, dir string) pathmatch.RootSample {
	t.Helper()
	disk := fsx.NewOS()
	out := pathmatch.RootSample{RootFolderID: 1, Path: dir}
	for _, name := range names {
		if err := disk.MkdirAll(path.Join(dir, path.Dir(name)), 0o755); err != nil {
			t.Fatal(err)
		}
		writeOS(t, path.Join(dir, name), "content of "+name)
		sum, err := hash(disk, path.Join(dir, name), 0)
		if err != nil {
			t.Fatal(err)
		}
		out.Samples = append(out.Samples, pathmatch.Sample{RelPath: name, SizeBytes: int64(len("content of " + name)), QuickHash: sum})
	}
	return out
}

func writeOS(t *testing.T, name, content string) {
	t.Helper()
	file, err := fsx.NewOS().Create(name)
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

// A copy has the same content; only the very folder shows the file its owner has just written.
func TestMatch_Proof(t *testing.T) {
	base := t.TempDir()
	owners, copied, other := base+"/owners", base+"/copy", base+"/elsewhere"
	root := onDisk(t, owners)
	onDisk(t, copied)
	if err := os.Symlink(owners, other); err != nil {
		t.Fatal(err)
	}
	prover := pathmatch.Prover{FS: fsx.NewOS(), Clock: clock.NewSystem(), BinDir: "bin"}
	// What a stopped program left behind, and a restore or rsync copied along.
	old, err := prover.Write(owners)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(copied+"/bin", 0o755); err != nil {
		t.Fatal(err)
	}
	writeOS(t, path.Join(copied, old.Name), old.Content)
	proof, err := prover.Write(owners)
	if err != nil {
		t.Fatal(err)
	}
	waited := 0
	match := func(proof *pathmatch.Proof, candidates ...string) pathmatch.Finding {
		asked := root
		asked.Proof = proof
		return pathmatch.Match(fsx.NewOS(), hash, asked, candidates, func(time.Duration) { waited++ })
	}
	for name, check := range map[string]struct{ got, want pathmatch.Finding }{
		"a copy is not the folder":   {match(&proof, copied), pathmatch.Finding{State: pathmatch.Unmapped}},
		"the folder by another path": {match(&proof, copied, other), pathmatch.Finding{State: pathmatch.Mapped, Path: other, Proven: true}},
		"no proof to be had":         {match(nil, copied), pathmatch.Finding{State: pathmatch.Mapped, Path: copied}},
		"a name outside the folder": {
			match(&pathmatch.Proof{Name: "../owners/" + proof.Name, Content: proof.Content}, owners),
			pathmatch.Finding{State: pathmatch.Unmapped},
		},
		"a name that is no proof": {
			match(&pathmatch.Proof{Name: "Alpha/a.mkv", Content: "content of Alpha/a.mkv"}, owners),
			pathmatch.Finding{State: pathmatch.Unmapped},
		},
	} {
		if check.got != check.want {
			t.Errorf("%s: %+v, want %+v", name, check.got, check.want)
		}
	}
	// A network share that shows the file only a moment later.
	late := pathmatch.Proof{Name: "bin/.solarr-same-folder-1-late", Content: "late"}
	asked := root
	asked.Proof = &late
	got := pathmatch.Match(fsx.NewOS(), hash, asked, []string{owners}, func(time.Duration) { writeOS(t, path.Join(owners, late.Name), late.Content) })
	if want := (pathmatch.Finding{State: pathmatch.Mapped, Path: owners, Proven: true}); got != want {
		t.Errorf("shown late: %+v, want %+v", got, want)
	}
}

func TestProver_RemovesItsProofs(t *testing.T) {
	now := clock.NewFakeAtEpoch()
	fsys := fsx.NewMem(now)
	prover := pathmatch.Prover{FS: fsys, Clock: now, BinDir: "bin"}
	write(t, fsys, "/lib/bin/kept.mkv", "recycled")
	// Left by a program that stopped before its time was up.
	left := "/lib/bin/.solarr-same-folder-" + "0-left"
	write(t, fsys, left, "old")
	now.Advance(pathmatch.ProofLife + time.Minute)
	proof, err := prover.Write("/lib")
	if err != nil {
		t.Fatal(err)
	}
	names := func() (out []string) {
		entries, err := fsys.ReadDir("/lib/bin")
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			out = append(out, entry.Name)
		}
		return out
	}
	if got := strings.Join(names(), " "); got != path.Base(proof.Name)+" kept.mkv" {
		t.Errorf("after writing: %s", got)
	}
	now.Advance(pathmatch.ProofLife + time.Second)
	for range 1000 {
		if len(names()) == 1 {
			return
		}
		time.Sleep(time.Millisecond) //nolint:forbidigo // the removal runs on its own once the clock has fired
	}
	t.Errorf("the proof stays: %v", names())
}
