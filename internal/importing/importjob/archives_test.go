package importjob_test

import (
	"archive/zip"
	"bytes"
	"log/slog"
	"math/rand/v2"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/model"
	importbatch "github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/importjob"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// zipped writes a zip of the named members.
func zipped(t *testing.T, fsys *fsx.Mem, absolute string, members map[string][]byte) {
	t.Helper()
	var packed bytes.Buffer
	writer := zip.NewWriter(&packed)
	for name, content := range members {
		member, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := member.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	put(t, fsys, absolute, packed.Bytes())
}

func put(t *testing.T, fsys *fsx.Mem, absolute string, content []byte) {
	t.Helper()
	if err := fsys.MkdirAll(filepath.Dir(absolute), 0o755); err != nil {
		t.Fatal(err)
	}
	file, err := fsys.Create(absolute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}

// track is a track's worth of noise, which compresses too little to look like a bomb; seed tells two apart.
func track(seed byte) []byte {
	content := make([]byte, 200*1024)
	_, _ = rand.NewChaCha8([32]byte{seed}).Read(content)
	return content
}

// imported runs one manual import of root and returns every unit as "where/path files [reason]".
func (fx *fixture) imported(t *testing.T, job *importjob.Job) []string {
	t.Helper()
	if err := fx.run(t, job, importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	sessions, err := fx.sessions().List(t.Context(), library.ImportDone, false)
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, session := range sessions {
		where := "source"
		if strings.HasPrefix(session.SourcePath, "/workspace/") {
			where = "archive"
		}
		units, err := fx.sessions().ListUnits(t.Context(), session.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, unit := range units {
			line := where + " " + unit.RelPath + " " + string('0'+rune(unit.FileCount))
			if strings.HasPrefix(unit.Reason, model.ReasonArchiveUnreadable+": ") {
				line += " unreadable"
			}
			lines = append(lines, line)
		}
	}
	slices.Sort(lines)
	return lines
}

func (fx *fixture) archiveJob() *importjob.Job {
	return importjob.NewJob(importjob.Config{
		FS: fx.fsys, Sessions: fx.sessions(), Policy: fixedPolicy(0.90), Importers: musicImporters(fx.tool, nil, nil),
		Unassigned: "music", Packs: library.NewPacks(fx.store), Workspace: "/workspace", ArchiveLimits: testArchiveLimits(),
		Clock: fx.clock, Logger: slog.New(slog.DiscardHandler),
	})
}

// An archive is inspected beside the source's loose files, not instead of them, and is itself no unit.
func TestJob_ImportsLooseFilesBesideArchives(t *testing.T) {
	fx := newFixture(t, "Artist - Loose/01 One.flac", "Artist - Loose/02 Two.flac")
	zipped(t, fx.fsys, filepath.Join(root, "Packed/Artist - Packed.zip"), map[string][]byte{"01.flac": track(1), "02.flac": track(2)})
	put(t, fx.fsys, filepath.Join(root, "Packed/notes.nfo"), []byte("x"))

	got := fx.imported(t, fx.archiveJob())
	want := []string{"archive Packed/Artist - Packed 2", "source Artist - Loose 2"}
	if !slices.Equal(got, want) {
		t.Errorf("units = %q, want %q", got, want)
	}
}

// One unreadable archive stops neither the others nor the loose files, and says why on a line of its own.
func TestJob_ReportsAnUnreadableArchiveAndImportsTheRest(t *testing.T) {
	fx := newFixture(t, "Artist - Loose/01 One.flac")
	zipped(t, fx.fsys, filepath.Join(root, "Artist - Packed.zip"), map[string][]byte{"01.flac": track(1)})
	put(t, fx.fsys, filepath.Join(root, "Broken.part01.rar"), []byte("x"))
	put(t, fx.fsys, filepath.Join(root, "Broken.part02.rar"), []byte("x"))

	got := fx.imported(t, fx.archiveJob())
	want := []string{"archive Artist - Packed 1", "source Artist - Loose 1", "source Broken.part01.rar 1 unreadable"}
	if !slices.Equal(got, want) {
		t.Errorf("units = %q, want %q", got, want)
	}
}

func TestJob_ReportsTheOnlyArchiveWhenItCannotBeOpened(t *testing.T) {
	fx := newFixture(t)
	put(t, fx.fsys, filepath.Join(root, "Broken.zip"), []byte("x"))

	if got, want := fx.imported(t, fx.archiveJob()), []string{"source Broken.zip 1 unreadable"}; !slices.Equal(got, want) {
		t.Errorf("units = %q, want %q", got, want)
	}
}

// A file both loose and inside the archive is imported once, from where it lies loose.
func TestJob_ImportsAFileHeldTwiceOnce(t *testing.T) {
	fx := newFixture(t)
	put(t, fx.fsys, filepath.Join(root, "Artist - Loose/01.flac"), track(1))
	zipped(t, fx.fsys, filepath.Join(root, "same.zip"), map[string][]byte{"01 copy.flac": track(1), "cover.jpg": []byte("art")})
	zipped(t, fx.fsys, filepath.Join(root, "Artist - Other.zip"), map[string][]byte{"01.flac": track(2)})

	got := fx.imported(t, fx.archiveJob())
	want := []string{"archive Artist - Other 1", "source Artist - Loose 1"}
	if !slices.Equal(got, want) {
		t.Errorf("units = %q, want %q", got, want)
	}
}

// A second import while a unit from an archive is held still takes the loose files.
func TestJob_ImportsLooseFilesAgainWhileAnArchivesUnitIsHeld(t *testing.T) {
	fx := newFixture(t)
	zipped(t, fx.fsys, filepath.Join(root, "Artist - Packed.zip"), map[string][]byte{"01.flac": track(1)})
	job := fx.archiveJob()
	fx.imported(t, job)
	put(t, fx.fsys, filepath.Join(root, "Artist - Later/01.flac"), track(3))

	got := fx.imported(t, job)
	if !slices.Contains(got, "source Artist - Later 1") || !slices.Contains(got, "archive Artist - Packed 1") {
		t.Errorf("units = %q, want the later loose album beside the held one", got)
	}
}

// bookLike is a music importer that takes book files, as the book and comic libraries' do.
type bookLike struct{ importbatch.Importer }

func (bookLike) TakesBookFiles() bool { return true }

// A comic beside an archive is loose media too, in a library that takes book files.
func TestJob_ImportsLooseComicsBesideAnArchive(t *testing.T) {
	fx := newFixture(t)
	put(t, fx.fsys, filepath.Join(root, "Loose/Night Harbor 001.cbr"), track(4))
	zipped(t, fx.fsys, filepath.Join(root, "Night Harbor 002.zip"), map[string][]byte{"Night Harbor 002.cbz": track(5)})
	importers := musicImporters(fx.tool, nil, nil)
	importers["music"] = bookLike{importers["music"]}
	job := importjob.NewJob(importjob.Config{
		FS: fx.fsys, Sessions: fx.sessions(), Policy: fixedPolicy(0.90), Importers: importers, Unassigned: "music",
		Packs: library.NewPacks(fx.store), Workspace: "/workspace", ArchiveLimits: testArchiveLimits(), Clock: fx.clock,
		Logger: slog.New(slog.DiscardHandler),
	})

	got := fx.imported(t, job)
	want := []string{"archive Night Harbor 002 1", "source Loose 1"}
	if !slices.Equal(got, want) {
		t.Errorf("units = %q, want %q", got, want)
	}
}

// An attempt that stopped after writing an unreadable archive's line starts over without tripping on it.
func TestJob_ResumesPastTheLineOfAnUnreadableArchive(t *testing.T) {
	fx := newFixture(t)
	put(t, fx.fsys, filepath.Join(root, "Broken.zip"), []byte("x"))
	id, err := fx.sessions().Create(t.Context(), library.NewSession{SourcePath: root, Origin: library.ImportOriginManual, Threshold: 0.90})
	if err != nil {
		t.Fatal(err)
	}
	units, err := fx.sessions().AddUnits(t.Context(), id, []library.NewUnit{{RelPath: "Broken.zip", Shape: "ALBUM", EvidenceJSON: "{}"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := fx.sessions().SetUnitDecisions(t.Context(), id, []library.UnitDecision{{
		UnitID: units[0], Decision: library.UnitSkip, Reason: model.ReasonArchiveUnreadable + ": x",
	}}); err != nil {
		t.Fatal(err)
	}

	if got, want := fx.imported(t, fx.archiveJob()), []string{"source Broken.zip 1 unreadable"}; !slices.Equal(got, want) {
		t.Errorf("units = %q, want %q", got, want)
	}
}
