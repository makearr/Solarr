package librarycheck_test

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/identify/audiotruth"
	"github.com/makearr/Solarr/internal/identify/findings"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/mediatool"
	"github.com/makearr/Solarr/internal/scanning/audiofacts"
	"github.com/makearr/Solarr/internal/service/librarycheck"
	"github.com/makearr/Solarr/migrations"
)

const (
	rootID   = 1
	rootPath = "/media/root"
	relPath  = "Album/01.mp3"
)

// meter answers one decode; seconds is how much of the 200 seconds the header states can be played.
type meter struct {
	seconds, silent int
	err             error
}

func (m *meter) DecodeAudio(context.Context, string) (mediatool.DecodeReport, error) {
	return mediatool.DecodeReport{Samples: int64(m.seconds) * 44100, Silence: time.Duration(m.silent) * time.Second}, m.err
}

func (*meter) MeanVolume(context.Context, string, float64, float64, mediatool.Band, bool) (float64, error) {
	return 0, errors.New("not asked for an mp3")
}

func (*meter) PCMMD5(context.Context, string, int) (string, error) {
	return "", errors.New("not asked for an mp3")
}

type prober struct{}

func (prober) ReadTags(_ context.Context, paths []string) ([]mediatool.Probe, error) {
	return []mediatool.Probe{{Path: paths[0], Measured: mediatool.Measured{Duration: 200 * time.Second, AudioCodec: "mp3", SampleRate: 44100}}}, nil
}

type fixture struct {
	engine *librarycheck.Engine
	meter  *meter
	fs     *fsx.Mem
	clock  *clock.Fake
	store  *store.Store
	root   librarycheck.Root
	object int64
}

// truncated is what was measured of a file that plays 29 of its 200 seconds.
func truncated() audiotruth.Facts {
	return audiotruth.Facts{ContainerMs: 200_000, Decoded: true, DecodedMs: 29_000, LossyOrigin: audiotruth.OriginNone, FlacMD5: audiotruth.MD5Unknown}
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	fake := clock.NewFakeAtEpoch()
	directory := t.TempDir()
	backups := filepath.Join(directory, "backups")
	if err := os.MkdirAll(backups, 0o755); err != nil {
		t.Fatal(err)
	}
	opened, err := store.Open(t.Context(), fake, store.Config{Name: "library", Path: filepath.Join(directory, "library.db"), Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = opened.Close() })
	owner, err := migrations.Library()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(t.Context(), opened, backups, owner); err != nil {
		t.Fatal(err)
	}
	mem := fsx.NewMem(fake)
	f := &fixture{meter: &meter{seconds: 29}, fs: mem, clock: fake, store: opened,
		root: librarycheck.Root{ID: rootID, Path: rootPath, Online: true, Writable: true}}
	if err := mem.MkdirAll(rootPath+"/Album", 0o755); err != nil {
		t.Fatal(err)
	}
	file, err := mem.Create(rootPath + "/" + relPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write([]byte("audio")); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	f.object = f.register(t)
	physical := library.NewPhysical(opened)
	bin := library.NewRecycleBin(opened, mem, fake)
	blocks, blocklist := library.NewBlockedContentStore(opened), library.NewBlocklistStore(opened)
	f.engine = &librarycheck.Engine{
		Facts: library.NewAudioFacts(opened), Findings: library.NewFindings(opened, fake),
		Measurer: audiofacts.Measurer{Meter: f.meter, FS: mem}, Probe: prober{},
		Roots:   func() []librarycheck.Root { return []librarycheck.Root{f.root} },
		Remover: library.NewRemoveAndBlock(bin, blocks, blocklist, library.NewDesired(opened), physical, func(int64) (string, bool) { return rootPath, true }),
		Blocks:  blocks, Blocklist: blocklist, Bin: bin, Physical: physical, FS: mem, Clock: fake, Logger: slog.New(slog.DiscardHandler),
		TagFailure: library.TagWriteAudioChanged,
	}
	f.measure(t, f.object, truncated())
	return f
}

func (f *fixture) register(t *testing.T) int64 {
	t.Helper()
	registered, err := library.NewPhysical(f.store).RegisterBatch(t.Context(), rootID, []library.PhysicalFile{
		{RelPath: relPath, SizeBytes: 5, QuickHash: "quick", FirstSeenAt: f.clock.Now()},
	})
	if err != nil {
		t.Fatal(err)
	}
	return registered[0].MediaObjectID
}

// measure stores facts for the file and runs the checks over them.
func (f *fixture) measure(t *testing.T, object int64, facts audiotruth.Facts) {
	t.Helper()
	if err := f.engine.Facts.Store(t.Context(), object, 5, facts, f.clock.Now().Unix()); err != nil {
		t.Fatal(err)
	}
	f.evaluate(t)
}

func (f *fixture) evaluate(t *testing.T) {
	t.Helper()
	if _, err := f.engine.Evaluate(t.Context(), 0, func(int) {}, nil); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) findings(t *testing.T, state findings.State) []library.Finding {
	t.Helper()
	found, err := f.engine.Findings.List(t.Context(), library.FindingFilter{
		State: state, Checks: []findings.Key{findings.AudioTruncated}, RootFolderIDs: []int64{rootID},
	}, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func (f *fixture) one(t *testing.T, state findings.State) library.Finding {
	t.Helper()
	found := f.findings(t, state)
	if len(found) != 1 {
		t.Fatalf("%s findings = %+v, want one", state, found)
	}
	return found[0]
}

func (f *fixture) exists() bool {
	_, err := f.fs.Stat(rootPath + "/" + relPath)
	return err == nil
}

func (f *fixture) fixSafe(t *testing.T) librarycheck.Outcome {
	t.Helper()
	outcome, err := f.engine.Fix(t.Context(), "batch", librarycheck.Selection{Checks: []findings.Key{findings.AudioTruncated}, Roots: []int64{rootID}}, func(int) {})
	if err != nil {
		t.Fatal(err)
	}
	return outcome
}

func TestFix_RemovesOnlyAFileThatFailsASecondTime(t *testing.T) {
	cases := []struct {
		name    string
		arrange func(*fixture)
		kept    string
	}{
		{"fails again", func(*fixture) {}, ""},
		{"passes now", func(f *fixture) { f.meter.seconds = 200 }, librarycheck.KeptPasses},
		{"cannot be measured", func(f *fixture) { f.meter.err = mediatool.ErrUnreadableStorage }, librarycheck.KeptUnmeasured},
		{"offline root", func(f *fixture) { f.root.Online = false }, librarycheck.KeptOffline},
		{"read-only root", func(f *fixture) { f.root.ReadOnly = true }, librarycheck.KeptReadOnly},
		{"unwritable root", func(f *fixture) { f.root.Writable = false }, librarycheck.KeptReadOnly},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			c.arrange(f)
			outcome := f.fixSafe(t)
			if c.kept == "" {
				if outcome.Done != 1 || f.exists() {
					t.Fatalf("outcome = %+v, file there = %t; want the file recycled", outcome, f.exists())
				}
				if fixed := f.one(t, findings.Fixed); fixed.BatchID != "batch" {
					t.Errorf("batch = %q", fixed.BatchID)
				}
				return
			}
			if want := (map[string]int{c.kept: 1}); outcome.Done != 0 || !maps.Equal(outcome.Kept, want) || !f.exists() {
				t.Fatalf("outcome = %+v, file there = %t; want kept as %s", outcome, f.exists(), c.kept)
			}
		})
	}
}

func TestFix_ADestructiveCheckIsNotPartOfAFilterFix(t *testing.T) {
	f := newFixture(t)
	facts := truncated()
	facts.DecodedMs, facts.SilenceMs = 200_000, 180_000
	f.measure(t, f.object, facts)
	// It still fails when measured again, so only its nature keeps it.
	f.meter.seconds, f.meter.silent = 200, 180
	outcome, err := f.engine.Fix(t.Context(), "batch", librarycheck.Selection{Checks: []findings.Key{findings.AudioSilencePadded}, Roots: []int64{rootID}}, func(int) {})
	if err != nil || outcome.Done != 0 || !f.exists() {
		t.Fatalf("outcome = %+v, err = %v, file there = %t; want nothing done", outcome, err, f.exists())
	}
}

func TestUndo_BringsTheFileBackUnblocksItAndKeepsItDismissed(t *testing.T) {
	f := newFixture(t)
	f.fixSafe(t)
	blocked, err := f.engine.Blocks.List(t.Context(), 0, 10)
	if err != nil || len(blocked) != 1 {
		t.Fatalf("blocks = %+v, %v; want one", blocked, err)
	}
	outcome, err := f.engine.Undo(t.Context(), "batch", 0)
	if err != nil || outcome.Done != 1 || !f.exists() {
		t.Fatalf("outcome = %+v, err = %v, file there = %t", outcome, err, f.exists())
	}
	if blocked, err := f.engine.Blocks.List(t.Context(), 0, 10); err != nil || len(blocked) != 0 {
		t.Fatalf("blocks after undo = %+v, %v", blocked, err)
	}
	f.one(t, findings.Dismissed)
	// The rescan registers the restored file under a new id; measuring it again must not raise what was set aside.
	f.measure(t, f.register(t), truncated())
	f.one(t, findings.Dismissed)
	if open := f.findings(t, findings.Open); len(open) != 0 {
		t.Fatalf("open = %+v, want none", open)
	}
}

func TestFindings_DismissedStaysUntilTheEvidenceChanges(t *testing.T) {
	f := newFixture(t)
	open := f.one(t, findings.Open)
	if moved, err := f.engine.Findings.Move(t.Context(), open.ID, findings.Open, findings.Dismissed, "", ""); err != nil || !moved {
		t.Fatalf("Move = %t, %v", moved, err)
	}
	f.evaluate(t)
	f.one(t, findings.Dismissed)
	facts := truncated()
	facts.DecodedMs = 50_000
	f.measure(t, f.object, facts)
	f.one(t, findings.Open)
}

func TestFindings_APassingFileClosesAndAFixedOneWaitsAWeek(t *testing.T) {
	f := newFixture(t)
	whole := truncated()
	whole.DecodedMs = 200_000
	f.measure(t, f.object, whole)
	f.one(t, findings.Fixed)
	f.clock.Advance(6 * 24 * time.Hour)
	f.measure(t, f.object, truncated())
	f.one(t, findings.Fixed)
	f.clock.Advance(2 * 24 * time.Hour)
	f.evaluate(t)
	f.one(t, findings.Open)
}

func TestEvaluate_AnOfflineRootRaisesAndClosesNothing(t *testing.T) {
	f := newFixture(t)
	f.root.Online = false
	whole := truncated()
	whole.DecodedMs = 200_000
	f.measure(t, f.object, whole)
	f.one(t, findings.Open)
}

func TestFindings_CountsFollowTheState(t *testing.T) {
	f := newFixture(t)
	count := func() int64 {
		counts, err := f.engine.Findings.OpenCounts(t.Context(), []int64{rootID})
		if err != nil {
			t.Fatal(err)
		}
		return counts[findings.AudioTruncated]
	}
	if got := count(); got != 1 {
		t.Fatalf("open = %d, want 1", got)
	}
	f.fixSafe(t)
	if got := count(); got != 0 {
		t.Fatalf("open after the fix = %d, want 0", got)
	}
}
