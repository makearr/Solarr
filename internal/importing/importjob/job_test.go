package importjob_test

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/storetest"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/importjob"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/metadata/acoustid"
	"github.com/makearr/Solarr/internal/platform/archive"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/mediatool"
	"github.com/makearr/Solarr/migrations"

	"log/slog"
)

const root = "/downloads/incoming"
const releaseGroupMBID = "49e5a381-3297-4e76-867b-7b5ddc80d5f9"

// fixedPolicy answers a constant commit threshold and never refuses anything
// by exclusion pattern -- the tests exercising ADR-53's own gate use their
// own fake (see poisoningPolicy below).
type fixedPolicy float64

func (p fixedPolicy) ImportAddUnknown() bool { return true }

func (p fixedPolicy) ImportAutoCommitConfidence() float64 { return float64(p) }

func (p fixedPolicy) RefusedByExclusion(string, string, *int64) (string, bool) { return "", false }

// pathTagTool answers ReadTags from a fixed table keyed by absolute path,
// carrying an error for any path listed in errPaths. failBatchOnce, when set,
// fails the whole call once for any batch containing that substring -- a
// transient failure that succeeds on retry, the shape a real network hiccup
// takes.
type pathTagTool struct {
	byPath        map[string]mediatool.Tags
	errPaths      map[string]bool
	failBatchOnce string

	// cancelAfterCalls, when non-zero, cancels cancelSourcePath's own session
	// the Nth time ReadTags runs -- a concurrent Cancel arriving mid-walk.
	cancelAfterCalls int
	cancelSourcePath string
	sessions         library.ImportSessions
	calls            int
	// onCall, when set, runs before every ReadTags call with the 1-based call
	// number -- a generic hook for injecting a concurrent action mid-walk
	// (todo 4.9's "assign a category later" test needs one between clusters).
	onCall func(callNumber int)
	// chromaprint is what Fingerprint answers; fingerprinted records what it was asked for.
	chromaprint   string
	fingerprinted []string
}

func (t *pathTagTool) Available(context.Context) error { return nil }

func (t *pathTagTool) ReadTags(ctx context.Context, paths []string) ([]mediatool.Probe, error) {
	t.calls++
	if t.cancelAfterCalls != 0 && t.calls == t.cancelAfterCalls {
		inspecting, _ := t.sessions.List(ctx, library.ImportInspecting, false)
		for _, session := range inspecting {
			if session.SourcePath == t.cancelSourcePath {
				_ = t.sessions.RequestCancel(ctx, session.ID)
			}
		}
	}
	if t.onCall != nil {
		t.onCall(t.calls)
	}
	if t.failBatchOnce != "" {
		for _, p := range paths {
			if strings.Contains(p, t.failBatchOnce) {
				t.failBatchOnce = ""
				return nil, errors.New("transient probe failure")
			}
		}
	}
	probes := make([]mediatool.Probe, len(paths))
	for i, p := range paths {
		if t.errPaths[p] {
			probes[i] = mediatool.Probe{Path: p, Err: errors.New("moov atom not found")}
			continue
		}
		probes[i] = mediatool.Probe{Path: p, Tags: t.byPath[p]}
	}
	return probes, nil
}

func (t *pathTagTool) WriteTags(context.Context, []mediatool.TagEdit) ([]mediatool.TagResult, error) {
	return nil, nil
}

func (*pathTagTool) AudioStreamMD5(context.Context, string) (string, error) {
	return "", mediatool.ErrToolMissing
}

func (t *pathTagTool) Fingerprint(_ context.Context, paths []string) ([]mediatool.Fingerprint, error) {
	t.fingerprinted = append(t.fingerprinted, paths...)
	prints := make([]mediatool.Fingerprint, len(paths))
	for i, p := range paths {
		prints[i] = mediatool.Fingerprint{Path: p, Chromaprint: t.chromaprint, Duration: 215 * time.Second}
	}
	return prints, nil
}

// fakeAcoustID stands in for the real lookup: a unit no tag could name, and one
// answer for whatever fingerprint it is handed.
type fakeAcoustID struct {
	enabled bool
	matches []acoustid.Match
	calls   int
}

func (f *fakeAcoustID) Enabled() bool { return f.enabled }

func (f *fakeAcoustID) Lookup(context.Context, string, time.Duration) ([]acoustid.Match, error) {
	f.calls++
	return f.matches, nil
}

func writeFile(t *testing.T, fsys *fsx.Mem, absolute string, sizeBytes int) {
	t.Helper()
	if err := fsys.MkdirAll(filepath.Dir(absolute), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	f, err := fsys.Create(absolute)
	if err != nil {
		t.Fatalf("Create(%q): %v", absolute, err)
	}
	if _, err := f.Write(make([]byte, sizeBytes)); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

type fixture struct {
	fsys  *fsx.Mem
	store *store.Store
	clock *clock.Fake
	tool  *pathTagTool
}

func newFixture(t *testing.T, files ...string) *fixture {
	t.Helper()
	directory := t.TempDir()
	backups := filepath.Join(directory, "backups")
	if err := os.MkdirAll(backups, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}

	fake := clock.NewFakeAtEpoch()
	memory := fsx.NewMem(fake)
	if err := memory.MkdirAll(root, 0o755); err != nil {
		t.Fatalf("MkdirAll(%q): %v", root, err)
	}
	for _, relPath := range files {
		writeFile(t, memory, filepath.Join(root, relPath), 200*1024)
	}

	opened, err := storetest.Open(t, fake, store.Config{
		Name: "library", Path: filepath.Join(directory, "library.db"),
		Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = opened.Close() })
	owner, err := migrations.Library()
	if err != nil {
		t.Fatalf("migrations: %v", err)
	}
	if err := store.Migrate(t.Context(), opened, backups, owner); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	return &fixture{
		fsys: memory, store: opened, clock: fake,
		tool: &pathTagTool{byPath: map[string]mediatool.Tags{}, errPaths: map[string]bool{}},
	}
}

// musicImporters is the job's importers with music alone, which also takes a session with no library.
func musicImporters(tool mediatool.Tool, committer music.UnitCommitter, acoustID music.AcoustIDLookup) map[string]batch.Importer {
	return map[string]batch.Importer{"music": music.NewImporter(music.ImporterConfig{
		Tool: tool, Committer: committer, AcoustID: acoustID, Logger: slog.New(slog.DiscardHandler),
	})}
}

func (f *fixture) job(t *testing.T, policy float64) *importjob.Job {
	t.Helper()
	return importjob.NewJob(importjob.Config{
		FS: f.fsys, Sessions: library.NewImportSessions(f.store), Policy: fixedPolicy(policy),
		Importers: musicImporters(f.tool, nil, nil), Unassigned: "music", Packs: library.NewPacks(f.store), Clock: f.clock, Logger: slog.New(slog.DiscardHandler),
	})
}

// jobWithAcoustID is job(), plus ADR-29's fingerprint rung.
func (f *fixture) jobWithAcoustID(t *testing.T, policy float64, lookup *fakeAcoustID) *importjob.Job {
	t.Helper()
	return importjob.NewJob(importjob.Config{
		FS: f.fsys, Sessions: library.NewImportSessions(f.store), Policy: fixedPolicy(policy),
		Importers: musicImporters(f.tool, nil, lookup), Unassigned: "music", Packs: library.NewPacks(f.store),
		Clock: f.clock, Logger: slog.New(slog.DiscardHandler),
	})
}

func (f *fixture) run(t *testing.T, job *importjob.Job, payload importjob.Payload) error {
	t.Helper()
	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	return job.Run(t.Context(), jobs.Job{Type: importjob.JobType, Payload: data})
}

func (f *fixture) sessions() library.ImportSessions { return library.NewImportSessions(f.store) }

// A unit with two files agreeing on a real embedded release-group MBID clears
// the default commit threshold (0.90 < confidenceReleaseGroup 0.95) and
// records COMMIT; the session reaches ImportDone.
func TestJob_IdentifiesAndCommitsAConfidentUnit(t *testing.T) {
	fx := newFixture(t, "Artist/Album/01.flac", "Artist/Album/02.flac")
	fx.tool.byPath[filepath.Join(root, "Artist/Album/01.flac")] =
		mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}
	fx.tool.byPath[filepath.Join(root, "Artist/Album/02.flac")] =
		mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}

	job := fx.job(t, 0.90)
	if err := fx.run(t, job, importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	sessions := fx.sessions()
	list, err := sessions.List(t.Context(), library.ImportDone, false)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("got %d done sessions, want 1", len(list))
	}
	// The session has no library, so the committed unit waits for one rather than counting as placed.
	if list[0].UnitsWaiting != 1 || list[0].UnitsCommitted != 0 || list[0].UnitsTotal != 1 {
		t.Errorf("counts = total=%d waiting=%d committed=%d, want 1/1/0", list[0].UnitsTotal, list[0].UnitsWaiting, list[0].UnitsCommitted)
	}

	units, err := sessions.ListUnits(t.Context(), list[0].ID)
	if err != nil {
		t.Fatalf("ListUnits: %v", err)
	}
	if len(units) != 1 || units[0].Decision != library.UnitCommit {
		t.Fatalf("units = %+v, want one COMMIT", units)
	}
	if units[0].Shape != library.UnitSet {
		t.Errorf("Shape = %q, want %q", units[0].Shape, library.UnitSet)
	}
}

// poisoningPolicy refuses one exact file name -- ADR-53's own refuse action,
// stood in for a real settings.MatchExclusion lookup the way fixedPolicy
// stands in for a real commit threshold.
type poisoningPolicy struct {
	fixedPolicy
	refuseName string
}

func (p poisoningPolicy) RefusedByExclusion(name, _ string, _ *int64) (string, bool) {
	if name == p.refuseName {
		return "*.exe", true
	}
	return "", false
}

// ADR-53/todo 4.15: an executable beside real audio poisons the whole unit --
// even though "virus.exe" itself never classifies as media (it lands in
// inspect.Unit.Other, not Media), the unit's own two real tracks must still
// be refused, not committed with the executable quietly ignored. Confident
// embedded MBIDs on both tracks prove the override actually happens: without
// it, this exact fixture would otherwise clear the commit threshold (see
// TestJob_IdentifiesAndCommitsAConfidentUnit's own identical tags).
func TestJob_PoisonsAUnitCarryingARefusedFile(t *testing.T) {
	fx := newFixture(t, "Artist/Album/01.flac", "Artist/Album/02.flac", "Artist/Album/virus.exe")
	fx.tool.byPath[filepath.Join(root, "Artist/Album/01.flac")] =
		mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}
	fx.tool.byPath[filepath.Join(root, "Artist/Album/02.flac")] =
		mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}

	job := importjob.NewJob(importjob.Config{
		FS: fx.fsys, Sessions: library.NewImportSessions(fx.store), Policy: poisoningPolicy{refuseName: "virus.exe"},
		Importers: musicImporters(fx.tool, nil, nil), Unassigned: "music", Packs: library.NewPacks(fx.store), Clock: fx.clock, Logger: slog.New(slog.DiscardHandler),
	})
	if err := fx.run(t, job, importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	sessions := fx.sessions()
	list, err := sessions.List(t.Context(), library.ImportDone, false)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("got %d done sessions, want 1", len(list))
	}
	if list[0].UnitsCommitted != 0 {
		t.Errorf("UnitsCommitted = %d, want 0", list[0].UnitsCommitted)
	}

	units, err := sessions.ListUnits(t.Context(), list[0].ID)
	if err != nil {
		t.Fatalf("ListUnits: %v", err)
	}
	if len(units) != 1 || units[0].Decision != library.UnitSkip {
		t.Fatalf("units = %+v, want one SKIP", units)
	}
	if !strings.HasPrefix(units[0].Reason, "BLOCKED_PATTERN") {
		t.Errorf("Reason = %q, want a BLOCKED_PATTERN prefix", units[0].Reason)
	}
	if !strings.Contains(units[0].Reason, "virus.exe") {
		t.Errorf("Reason = %q, want it to name the refused file", units[0].Reason)
	}
}

// A Blu-ray folder is one unit that is queued for a person with the disc-structure reason and never reaches an importer.
func TestJob_HoldsADiscStructureForReview(t *testing.T) {
	fx := newFixture(t, "Invented Film (2001)/BDMV/STREAM/00000.m2ts", "Invented Film (2001)/BDMV/STREAM/00001.m2ts")
	job := importjob.NewJob(importjob.Config{
		FS: fx.fsys, Sessions: library.NewImportSessions(fx.store), Policy: poisoningPolicy{refuseName: "none.exe"},
		Importers: musicImporters(fx.tool, nil, nil), Unassigned: "music", Packs: library.NewPacks(fx.store), Clock: fx.clock, Logger: slog.New(slog.DiscardHandler),
	})
	if err := fx.run(t, job, importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	sessions := fx.sessions()
	list, err := sessions.List(t.Context(), library.ImportDone, false)
	if err != nil || len(list) != 1 {
		t.Fatalf("List = %+v, %v, want one done session", list, err)
	}
	units, err := sessions.ListUnits(t.Context(), list[0].ID)
	if err != nil {
		t.Fatalf("ListUnits: %v", err)
	}
	if len(units) != 1 || units[0].Decision != library.UnitQueue || !strings.HasPrefix(units[0].Reason, "DISC_STRUCTURE") {
		t.Errorf("units = %+v, want one QUEUE with the DISC_STRUCTURE reason", units)
	}
}

// recordingImporter is a media type's own importer that commits every unit it is handed and remembers them.
type recordingImporter struct{ handed []string }

func (r *recordingImporter) ImportBatch(_ context.Context, request batch.Request) (batch.Result, error) {
	result := batch.Result{Placements: make([]*library.Placement, len(request.Units))}
	for index, unit := range request.Units {
		r.handed = append(r.handed, unit.Directory)
		result.Decisions = append(result.Decisions, library.UnitDecision{UnitID: request.UnitIDs[index], Decision: library.UnitCommit, Confidence: 1})
	}
	return result, nil
}

// The refuse action is the job's, not music's: a library whose type imports in its own way never sees a poisoned
// unit, and the clean one beside it is still handed over.
func TestJob_PoisonsARefusedUnitBeforeAnyMediaTypeSeesIt(t *testing.T) {
	fx := newFixture(t, "Show/Season 1/e01.mkv", "Show/Season 1/virus.exe", "Other/Season 1/e01.mkv")
	own := &recordingImporter{}
	catID := int64(7)
	job := importjob.NewJob(importjob.Config{
		FS: fx.fsys, Sessions: library.NewImportSessions(fx.store), Policy: poisoningPolicy{refuseName: "virus.exe"},
		Importers: map[string]batch.Importer{"tv": own}, MediaTypeOf: func(int64) string { return "tv" },
		Packs: library.NewPacks(fx.store), Clock: fx.clock, Logger: slog.New(slog.DiscardHandler),
	})
	if err := fx.run(t, job, importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual, CategoryID: &catID}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !reflect.DeepEqual(own.handed, []string{"Other/Season 1"}) {
		t.Errorf("handed to the media type: %v, want only the clean unit", own.handed)
	}
	done, _ := fx.sessions().List(t.Context(), library.ImportDone, false)
	units, err := fx.sessions().ListUnits(t.Context(), done[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	decisions := map[string]string{}
	for _, unit := range units {
		decisions[unit.RelPath] = unit.Decision
	}
	if want := map[string]string{"Show/Season 1": library.UnitSkip, "Other/Season 1": library.UnitCommit}; !reflect.DeepEqual(decisions, want) {
		t.Errorf("decisions = %v, want %v", decisions, want)
	}
}

// flooredImporter is a recordingImporter whose type keeps files under a size out of its imports, as video does.
type flooredImporter struct{ recordingImporter }

func (flooredImporter) MediaSizeFloorBytes() int64 { return 180 * 1024 }

// The walk leaves out what the library's type says is too small to be media, whatever the file is called.
func TestJob_WalksWithTheMediaTypesOwnSizeFloor(t *testing.T) {
	fx := newFixture(t, "Show/Season 1/e01.mkv")
	writeFile(t, fx.fsys, filepath.Join(root, "Show/Season 1/e02.mkv"), 150*1024)
	own := &flooredImporter{}
	catID := int64(7)
	job := importjob.NewJob(importjob.Config{
		FS: fx.fsys, Sessions: library.NewImportSessions(fx.store), Policy: fixedPolicy(0.9),
		Importers: map[string]batch.Importer{"tv": own}, MediaTypeOf: func(int64) string { return "tv" },
		Packs: library.NewPacks(fx.store), Clock: fx.clock, Logger: slog.New(slog.DiscardHandler),
	})
	if err := fx.run(t, job, importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual, CategoryID: &catID}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	done, _ := fx.sessions().List(t.Context(), library.ImportDone, false)
	units, err := fx.sessions().ListUnits(t.Context(), done[0].ID)
	if err != nil || len(units) != 1 || units[0].FileCount != 1 {
		t.Fatalf("units = %+v, %v; want one unit holding the episode alone", units, err)
	}
}

// A session that committed a unit says so, so the vap edition's tracklist is fetched at once.
func TestJob_TellsOnCommittedOnlyWhenAUnitCommitted(t *testing.T) {
	for _, tagged := range []bool{true, false} {
		fx := newFixture(t, "Artist/Album/01.flac")
		if tagged {
			fx.tool.byPath[filepath.Join(root, "Artist/Album/01.flac")] =
				mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}
		}
		told := 0
		job := importjob.NewJob(importjob.Config{
			FS: fx.fsys, Sessions: library.NewImportSessions(fx.store), Policy: fixedPolicy(0.90),
			Importers: musicImporters(fx.tool, nil, nil), Unassigned: "music", Packs: library.NewPacks(fx.store), Clock: fx.clock, Logger: slog.New(slog.DiscardHandler),
			OnCommitted: func(context.Context) { told++ },
		})
		if err := fx.run(t, job, importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual}); err != nil {
			t.Fatalf("Run: %v", err)
		}
		want := 0
		if tagged {
			want = 1
		}
		if told != want {
			t.Errorf("tagged=%v: OnCommitted called %d times, want %d", tagged, told, want)
		}
	}
}

// No embedded identity at all: the unit queues rather than guessing.
func TestJob_QueuesAnUnidentifiedUnit(t *testing.T) {
	fx := newFixture(t, "Artist/Album/01.flac")

	job := fx.job(t, 0.90)
	if err := fx.run(t, job, importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	sessions := fx.sessions()
	list, err := sessions.List(t.Context(), library.ImportDone, false)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	units, err := sessions.ListUnits(t.Context(), list[0].ID)
	if err != nil {
		t.Fatalf("ListUnits: %v", err)
	}
	if len(units) != 1 || units[0].Decision != library.UnitQueue {
		t.Fatalf("units = %+v, want one QUEUE", units)
	}
}

// Every file in the unit unreadable: recorded as FAILED, not left silently at
// the QUEUE default and not propagated as a job failure -- one bad unit must
// not stop the rest of a resumable walk.
func TestJob_RecordsFailedForAnUnreadableUnit(t *testing.T) {
	fx := newFixture(t, "Artist/Album/01.flac")
	fx.tool.errPaths[filepath.Join(root, "Artist/Album/01.flac")] = true

	job := fx.job(t, 0.90)
	if err := fx.run(t, job, importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	sessions := fx.sessions()
	list, err := sessions.List(t.Context(), library.ImportDone, false)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	units, err := sessions.ListUnits(t.Context(), list[0].ID)
	if err != nil {
		t.Fatalf("ListUnits: %v", err)
	}
	if len(units) != 1 || units[0].Decision != library.UnitFailed {
		t.Fatalf("units = %+v, want one FAILED", units)
	}
}

// A loose file is one import of its own: the session keeps the file's own path, and what else lies beside it is another download's.
func TestJob_ImportsALooseFileAlone(t *testing.T) {
	fx := newFixture(t, "One.flac", "Two.flac", "Artist/Album/01.flac")
	loose := filepath.Join(root, "One.flac")

	if err := fx.run(t, fx.job(t, 0.90), importjob.Payload{SourcePath: loose, Origin: library.ImportOriginWatched}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	list, err := fx.sessions().List(t.Context(), library.ImportDone, false)
	if err != nil || len(list) != 1 || list[0].SourcePath != loose {
		t.Fatalf("sessions = %+v, %v, want one done for the file", list, err)
	}
	units, err := fx.sessions().ListUnits(t.Context(), list[0].ID)
	if err != nil || len(units) != 1 || units[0].RelPath != "" || units[0].FileCount != 1 {
		t.Fatalf("units = %+v, %v, want one of one file", units, err)
	}
	media, err := fx.sessions().ListUnitMedia(t.Context(), units[0].ID)
	if err != nil || len(media) != 1 || media[0].RelPath != "One.flac" {
		t.Errorf("media = %+v, %v, want the file kept for a commit by hand", media, err)
	}
}

// The exact scenario resumeOrCreate exists for: a job's own executor retries
// on a plain error, and a retry of the same payload must resume the session
// an interrupted first attempt already started, not duplicate it or its
// already-committed units.
func TestJob_ResumesRatherThanDuplicatingOnARetry(t *testing.T) {
	fx := newFixture(t, "Artist/Album1/01.flac", "Artist/Album2/01.flac")
	fx.tool.byPath[filepath.Join(root, "Artist/Album1/01.flac")] =
		mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}
	fx.tool.byPath[filepath.Join(root, "Artist/Album2/01.flac")] =
		mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}
	// Album2 is lexically after Album1, so this fails the second cluster's
	// probe on the first attempt only -- a transient failure, not a bad file.
	fx.tool.failBatchOnce = "Album2"

	job := fx.job(t, 0.90)
	payload := importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual}

	if err := fx.run(t, job, payload); err == nil {
		t.Fatal("first Run succeeded, want the injected transient failure to have stopped it")
	}
	sessions := fx.sessions()
	inspecting, err := sessions.List(t.Context(), library.ImportInspecting, false)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	// The second album is listed and undecided until the retry.
	if len(inspecting) != 1 || inspecting[0].UnitsTotal != 2 || inspecting[0].UnitsWaiting != 1 {
		t.Fatalf("after the interrupted run, sessions = %+v, want 1 INSPECTING session with one unit decided",
			inspecting)
	}

	if err := fx.run(t, job, payload); err != nil {
		t.Fatalf("retried Run: %v", err)
	}

	done, err := sessions.List(t.Context(), library.ImportDone, false)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(done) != 1 {
		t.Fatalf("got %d done sessions after the retry, want 1 (the same one resumed): %+v", len(done), done)
	}
	if done[0].ID != inspecting[0].ID {
		t.Errorf("the retry created a new session (%d) instead of resuming the interrupted one (%d)",
			done[0].ID, inspecting[0].ID)
	}
	units, err := sessions.ListUnits(t.Context(), done[0].ID)
	if err != nil {
		t.Fatalf("ListUnits: %v", err)
	}
	if len(units) != 2 {
		t.Fatalf("got %d units after the retry, want 2 (no duplicate of Album1): %+v", len(units), units)
	}
}

// The source's own folder is the walk's last cluster; a crash after it must finish the session, not walk and add everything again.
func TestJob_ACrashAfterTheRootClusterDoesNotWalkTheSourceAgain(t *testing.T) {
	fx := newFixture(t, "01.flac", "02.flac")
	sessions := fx.sessions()
	sessionID, err := sessions.Create(t.Context(), library.NewSession{
		SourcePath: root, Origin: library.ImportOriginManual, Threshold: 0.9, StartedAt: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sessions.AddUnits(t.Context(), sessionID, []library.NewUnit{{RelPath: "", Shape: "folder", FileCount: 2, EvidenceJSON: "{}"}}); err != nil {
		t.Fatal(err)
	}

	if err := fx.run(t, fx.job(t, 0.90), importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	done, err := sessions.List(t.Context(), library.ImportDone, false)
	if err != nil || len(done) != 1 || done[0].ID != sessionID {
		t.Fatalf("done = %+v, %v; want the interrupted session finished", done, err)
	}
	if units, _ := sessions.ListUnits(t.Context(), sessionID); len(units) != 1 {
		t.Errorf("units = %+v, want the one recorded before the crash, none added again", units)
	}
}

// The executor gives up after the last attempt; the session must say so, or the Import page and the download wait for ever.
func TestJob_ClosesTheSessionAsFailedOnTheLastAttempt(t *testing.T) {
	fx := newFixture(t, "Artist/Album1/01.flac", "Artist/Album2/01.flac")
	fx.tool.failBatchOnce = "Album2"
	job := fx.job(t, 0.90)
	data, err := json.Marshal(importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual})
	if err != nil {
		t.Fatal(err)
	}

	err = job.Run(t.Context(), jobs.Job{Type: importjob.JobType, Payload: data, Attempts: 2, MaxAttempts: 3})
	if err == nil {
		t.Fatal("Run succeeded, want the injected failure")
	}
	failed, listErr := fx.sessions().List(t.Context(), library.ImportFailed, false)
	if listErr != nil || len(failed) != 1 || failed[0].Error != err.Error() {
		t.Errorf("failed sessions = %+v (%v), want one carrying %q", failed, listErr, err)
	}
}

// A session no job carries any more (a crash on the last attempt, an older build) is closed at start-up; one with a job is left.
func TestCloseOrphanedSessions_FailsOnlyTheSessionsNoJobCarries(t *testing.T) {
	fx := newFixture(t, "Artist/Album1/01.flac", "Artist/Album2/01.flac")
	fx.tool.failBatchOnce = "Album2"
	job := fx.job(t, 0.90)
	if err := fx.run(t, job, importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual}); err == nil {
		t.Fatal("Run succeeded, want the injected failure")
	}

	carried := func(context.Context, string) (bool, error) { return true, nil }
	if closed, err := importjob.CloseOrphanedSessions(t.Context(), fx.sessions(), carried, fx.clock.Now()); err != nil || closed != 0 {
		t.Fatalf("with a job carrying it: closed %d, %v; want 0", closed, err)
	}
	orphaned := func(_ context.Context, key string) (bool, error) { return key != importjob.ActionKeyFor(root), nil }
	if closed, err := importjob.CloseOrphanedSessions(t.Context(), fx.sessions(), orphaned, fx.clock.Now()); err != nil || closed != 1 {
		t.Fatalf("with no job: closed %d, %v; want 1", closed, err)
	}
	failed, err := fx.sessions().List(t.Context(), library.ImportFailed, false)
	if err != nil || len(failed) != 1 || failed[0].Error == "" {
		t.Errorf("failed sessions = %+v (%v), want the orphan with a reason", failed, err)
	}
	units, err := fx.sessions().ListUnits(t.Context(), failed[0].ID)
	if err != nil || len(units) != 2 || units[1].Decision != library.UnitFailed || !strings.HasPrefix(units[1].Reason, "the import could not finish: ") {
		t.Errorf("units = %+v (%v), want the undecided one failed with a reason", units, err)
	}
}

// A re-grab of the same release lands in the same folder; its new acquisition must not resume the old session.
func TestJob_ASessionOfAnotherDownloadIsNotResumed(t *testing.T) {
	fx := newFixture(t, "Artist/Album1/01.flac", "Artist/Album2/01.flac")
	fx.tool.failBatchOnce = "Album2"
	job := fx.job(t, 0.90)
	first, second := int64(1), int64(2)

	if err := fx.run(t, job, importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual, AcquisitionID: &first}); err == nil {
		t.Fatal("first Run succeeded, want the injected failure")
	}
	if err := fx.run(t, job, importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual, AcquisitionID: &second}); err != nil {
		t.Fatalf("second Run: %v", err)
	}
	superseded, err := fx.sessions().List(t.Context(), library.ImportFailed, false)
	if err != nil || len(superseded) != 1 || superseded[0].AcquisitionID == nil || *superseded[0].AcquisitionID != first {
		t.Errorf("failed sessions = %+v (%v), want the first download's, closed", superseded, err)
	}
	done, err := fx.sessions().List(t.Context(), library.ImportDone, false)
	if err != nil || len(done) != 1 || done[0].AcquisitionID == nil || *done[0].AcquisitionID != second {
		t.Errorf("done sessions = %+v (%v), want one for the second download", done, err)
	}
}

// A resumed run keeps what its session was started with (answered 2026-09-24): an interrupted
// preview retried as a plain import still holds every unit for review.
func TestJob_AResumedPreviewStaysAPreview(t *testing.T) {
	fx := newFixture(t, "Artist/Album1/01.flac", "Artist/Album2/01.flac")
	fx.tool.byPath[filepath.Join(root, "Artist/Album1/01.flac")] =
		mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}
	fx.tool.byPath[filepath.Join(root, "Artist/Album2/01.flac")] =
		mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}
	fx.tool.failBatchOnce = "Album2"

	job := fx.job(t, 0.90)
	if err := fx.run(t, job, importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual, Preview: true}); err == nil {
		t.Fatal("first Run succeeded, want the injected failure")
	}
	if err := fx.run(t, job, importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual}); err != nil {
		t.Fatalf("retried Run: %v", err)
	}

	done, err := fx.sessions().List(t.Context(), library.ImportDone, false)
	if err != nil || len(done) != 1 {
		t.Fatalf("List: %v %+v", err, done)
	}
	units, err := fx.sessions().ListUnits(t.Context(), done[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, unit := range units {
		if unit.Decision != library.UnitQueue || unit.Reason != batch.ReasonPreview {
			t.Errorf("%s: %s %q, want held for review like the rest of the preview", unit.RelPath, unit.Decision, unit.Reason)
		}
	}
}

// resumeOrCreate must match on source path, not just "any session in
// progress" -- two different imports interrupted at the same time must each
// resume their own session, never each other's.
func TestJob_ResumesTheMatchingSessionWhenSeveralAreInProgress(t *testing.T) {
	const rootB = "/downloads/other"
	fx := newFixture(t, "Artist/Album1/01.flac", "Artist/Album2/01.flac")
	writeFile(t, fx.fsys, rootB+"/Band/Record/01.flac", 200*1024)
	fx.tool.byPath[filepath.Join(root, "Artist/Album1/01.flac")] =
		mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}
	fx.tool.byPath[filepath.Join(root, "Artist/Album2/01.flac")] =
		mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}
	fx.tool.byPath[filepath.Join(rootB, "Band/Record/01.flac")] =
		mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}

	job := fx.job(t, 0.90)
	payloadA := importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual}
	payloadB := importjob.Payload{SourcePath: rootB, Origin: library.ImportOriginManual}

	fx.tool.failBatchOnce = "Album2"
	if err := fx.run(t, job, payloadA); err == nil {
		t.Fatal("Run for A succeeded, want the injected failure to have stopped it")
	}
	if err := fx.run(t, job, payloadB); err != nil {
		t.Fatalf("Run for B: %v", err)
	}

	sessions := fx.sessions()
	inspecting, err := sessions.List(t.Context(), library.ImportInspecting, false)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(inspecting) != 1 || inspecting[0].SourcePath != root {
		t.Fatalf("in-progress sessions = %+v, want exactly A still INSPECTING", inspecting)
	}

	if err := fx.run(t, job, payloadA); err != nil {
		t.Fatalf("retried Run for A: %v", err)
	}

	done, err := sessions.List(t.Context(), library.ImportDone, false)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(done) != 2 {
		t.Fatalf("got %d done sessions, want 2 (A resumed, B untouched): %+v", len(done), done)
	}
	for _, s := range done {
		if s.SourcePath == root && s.UnitsTotal != 2 {
			t.Errorf("A's resumed session has %d units, want 2 (no duplicate of Album1)", s.UnitsTotal)
		}
		if s.SourcePath == rootB && s.UnitsTotal != 1 {
			t.Errorf("B's session has %d units, want 1, untouched by A's retry", s.UnitsTotal)
		}
	}
}

// A cancel between two clusters stops the walk at the next boundary and keeps whatever already committed.
func TestJob_StopsAtTheNextClusterBoundaryWhenCancelled(t *testing.T) {
	fx := newFixture(t, "Artist/Album1/01.flac", "Artist/Album2/01.flac")
	fx.tool.byPath[filepath.Join(root, "Artist/Album1/01.flac")] =
		mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}
	fx.tool.byPath[filepath.Join(root, "Artist/Album2/01.flac")] =
		mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}
	fx.tool.sessions = fx.sessions()
	fx.tool.cancelSourcePath = root
	fx.tool.cancelAfterCalls = 1 // requested while Album1's own probe call runs

	job := fx.job(t, 0.90)
	payload := importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual}
	if err := fx.run(t, job, payload); err != nil {
		t.Fatalf("Run: %v", err)
	}

	cancelled, err := fx.sessions().List(t.Context(), library.ImportCancelled, false)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(cancelled) != 1 {
		t.Fatalf("got %d CANCELLED sessions, want 1: %+v", len(cancelled), cancelled)
	}
	if cancelled[0].UnitsTotal != 1 {
		t.Errorf("UnitsTotal = %d, want 1 (Album1 committed before the cancel stopped Album2)",
			cancelled[0].UnitsTotal)
	}
	if fx.tool.calls != 1 {
		t.Errorf("ReadTags was called %d times, want 1 -- Album2 must never have been probed", fx.tool.calls)
	}
}

// A session left CANCELLING by a crash is finished as cancelled on the next Run, never resumed.
func TestJob_FinishesAnAlreadyCancellingSessionWithoutResuming(t *testing.T) {
	fx := newFixture(t, "Artist/Album1/01.flac")
	sessions := fx.sessions()
	id, err := sessions.Create(t.Context(), library.NewSession{
		SourcePath: root, Origin: library.ImportOriginManual, StartedAt: fx.clock.Now().Unix(),
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := sessions.RequestCancel(t.Context(), id); err != nil {
		t.Fatalf("RequestCancel: %v", err)
	}

	job := fx.job(t, 0.90)
	payload := importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual}
	if err := fx.run(t, job, payload); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if fx.tool.calls != 0 {
		t.Errorf("ReadTags was called %d times, want 0 -- an already-cancelling session must not be walked", fx.tool.calls)
	}
	got, err := sessions.Get(t.Context(), id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.State != library.ImportCancelled {
		t.Errorf("State = %q, want %q", got.State, library.ImportCancelled)
	}
}

func TestJob_FailsTerminallyForAPayloadItCannotRead(t *testing.T) {
	fx := newFixture(t)
	job := fx.job(t, 0.90)

	err := job.Run(t.Context(), jobs.Job{Type: importjob.JobType, Payload: []byte("{not json")})
	var classified *jobs.Error
	if !errors.As(err, &classified) || classified.Class != jobs.ClassTerminal {
		t.Errorf("Run = %v, want a terminal error: a bad payload will not parse next time", err)
	}
}

// A fresh run's estimate is a plain, tag-free unit count -- no probes at all,
// since EstimateUnits never touches the tool.
func TestJob_RecordsAUnitsEstimate(t *testing.T) {
	fx := newFixture(t, "Artist/Album1/01.flac", "Artist/Album2/01.flac")
	fx.tool.byPath[filepath.Join(root, "Artist/Album1/01.flac")] =
		mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}
	fx.tool.byPath[filepath.Join(root, "Artist/Album2/01.flac")] =
		mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}

	job := fx.job(t, 0.90)
	if err := fx.run(t, job, importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	done, err := fx.sessions().List(t.Context(), library.ImportDone, false)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(done) != 1 || done[0].UnitsEstimated == nil || *done[0].UnitsEstimated != 2 {
		t.Fatalf("sessions = %+v, want one with UnitsEstimated=2", done)
	}
}

// The estimate is computed once, not recomputed on a resumed retry -- proven
// by adding a third album to the tree between the interrupted attempt and its
// retry: a recompute would see 3, the frozen estimate from before the retry
// still reads 2.
func TestJob_DoesNotRecomputeTheEstimateOnAResume(t *testing.T) {
	fx := newFixture(t, "Artist/Album1/01.flac", "Artist/Album2/01.flac")
	fx.tool.byPath[filepath.Join(root, "Artist/Album1/01.flac")] =
		mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}
	fx.tool.byPath[filepath.Join(root, "Artist/Album2/01.flac")] =
		mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}
	fx.tool.failBatchOnce = "Album2"

	job := fx.job(t, 0.90)
	payload := importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual}
	if err := fx.run(t, job, payload); err == nil {
		t.Fatal("first Run succeeded, want the injected transient failure to have stopped it")
	}

	writeFile(t, fx.fsys, filepath.Join(root, "Artist/Album3/01.flac"), 200*1024)
	fx.tool.byPath[filepath.Join(root, "Artist/Album3/01.flac")] =
		mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}

	if err := fx.run(t, job, payload); err != nil {
		t.Fatalf("retried Run: %v", err)
	}

	done, err := fx.sessions().List(t.Context(), library.ImportDone, false)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(done) != 1 || done[0].UnitsEstimated == nil || *done[0].UnitsEstimated != 2 {
		t.Fatalf("sessions = %+v, want the frozen estimate of 2, not a recompute seeing Album3", done)
	}
	if done[0].UnitsTotal != 3 {
		t.Errorf("UnitsTotal = %d, want 3 (Album3 was found and processed)", done[0].UnitsTotal)
	}
}

// Two flat "albums" dropped in the same directory with restarting track
// numbers split into two units by the track-continuity structural fallback
// (no tags feed GROUP itself, per Job.Run's own WalkOptions{}) -- one
// cluster, two units, each with its own confident, distinct MBID, exactly
// the shape identifyCluster's bounded fan-out must map back to the right
// ids. Both must independently reach COMMIT: AddUnits' own insert-time
// default is QUEUE at confidence 0, the same shape a *dropped* decision
// would leave behind, so anything less than "both really COMMIT" is a sign
// one unit's real result landed on the other's row, or was lost.
// Mutation-tested: writing every goroutine's result to decisions[0] instead
// of decisions[i] passes every other test in this file and is only caught here.
func TestJob_MapsEachUnitInAClusterToItsOwnDecision(t *testing.T) {
	const otherReleaseGroupMBID = "12da0d0b-fcd0-499d-847f-d977177a2f87"
	fx := newFixture(t)
	write := func(relPath string) {
		writeFile(t, fx.fsys, filepath.Join(root, relPath), 200*1024)
		fx.clock.Advance(time.Minute)
	}
	write("Messy/01 First.flac")
	write("Messy/02 Second.flac")
	write("Messy/01 Third.flac")
	write("Messy/02 Fourth.flac")
	fx.tool.byPath[filepath.Join(root, "Messy/01 First.flac")] =
		mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}
	fx.tool.byPath[filepath.Join(root, "Messy/01 Third.flac")] =
		mediatool.Tags{"musicbrainz_releasegroupid": otherReleaseGroupMBID}

	job := fx.job(t, 0.90)
	if err := fx.run(t, job, importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	done, err := fx.sessions().List(t.Context(), library.ImportDone, false)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(done) != 1 || done[0].UnitsTotal != 2 || done[0].UnitsWaiting != 2 {
		t.Fatalf("sessions = %+v, want one session with 2 units, both decided to import and waiting for a library", done)
	}
	units, err := fx.sessions().ListUnits(t.Context(), done[0].ID)
	if err != nil {
		t.Fatalf("ListUnits: %v", err)
	}
	if len(units) != 2 {
		t.Fatalf("units = %+v, want 2", units)
	}
	for _, u := range units {
		if u.Decision != library.UnitCommit || u.Confidence == 0 {
			t.Errorf("unit %+v, want COMMIT with a real confidence -- QUEUE/0 is what a dropped decision looks like", u)
		}
	}
}

// commitCluster reads the session's own category fresh every cluster rather
// than trusting the job's frozen enqueue-time payload (job.go's own doc
// comment on commitCluster) -- todo 4.9's "assign a category later" UI
// action can set import_session.category_id while a session is still
// INSPECTING, and a cluster committed after that must place into it. Two
// separate top-level directories make two separate clusters
// (TestJob_StopsAtTheNextClusterBoundaryWhenCancelled already relies on the
// same split); the category is set between them, during the first cluster's
// own probe.
func TestJob_PicksUpACategoryAssignedMidRun(t *testing.T) {
	fx := newFixture(t, "Artist/Album1/01.flac", "Artist/Album2/01.flac")
	fx.tool.byPath[filepath.Join(root, "Artist/Album1/01.flac")] =
		mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}
	fx.tool.byPath[filepath.Join(root, "Artist/Album2/01.flac")] =
		mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}

	sessions := fx.sessions()
	identity := library.NewIdentity(fx.store)
	resolutions, err := identity.ResolveWorksDetailed(t.Context(), fx.clock.Now(), []library.WorkLink{{
		Provider: "test", ExternalID: t.Name(),
		Work: library.WorkIdentity{MediaType: "music", CanonicalTitle: t.Name(), SortTitle: t.Name()},
	}})
	if err != nil {
		t.Fatalf("seed work: %v", err)
	}
	committer := &fakeCommitter{workID: resolutions[0].WorkID}

	fx.tool.onCall = func(callNumber int) {
		if callNumber != 1 {
			return
		}
		inspecting, err := sessions.List(t.Context(), library.ImportInspecting, false)
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		for _, s := range inspecting {
			if s.SourcePath == root {
				if err := sessions.SetCategory(t.Context(), s.ID, 9); err != nil {
					t.Fatalf("SetCategory: %v", err)
				}
			}
		}
	}

	job := importjob.NewJob(importjob.Config{
		FS: fx.fsys, Sessions: sessions, Policy: fixedPolicy(0.90),
		Importers: musicImporters(fx.tool, committer, nil), Unassigned: "music", Packs: library.NewPacks(fx.store), Clock: fx.clock, Logger: slog.New(slog.DiscardHandler),
	})
	// A download folder's own transfer order travels with the payload to every commit.
	payload := importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual, TransferLadder: []string{"copy"}}
	if err := fx.run(t, job, payload); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !reflect.DeepEqual(committer.lastLadder, []string{"copy"}) {
		t.Errorf("committed with ladder %v, want the payload's [copy]", committer.lastLadder)
	}

	done, err := sessions.List(t.Context(), library.ImportDone, false)
	if err != nil || len(done) != 1 {
		t.Fatalf("List: %v, %+v", err, done)
	}
	units, err := sessions.ListUnits(t.Context(), done[0].ID)
	if err != nil || len(units) != 2 {
		t.Fatalf("ListUnits: %v, %+v", err, units)
	}
	for _, u := range units {
		switch u.RelPath {
		case "Artist/Album1":
			if u.WorkID != nil {
				t.Errorf("Album1 WorkID = %v, want nil -- its own cluster ran before the category was set", u.WorkID)
			}
		case "Artist/Album2":
			if u.WorkID == nil {
				t.Error("Album2 WorkID is nil, want placed -- its own cluster ran after the category was set")
			}
		default:
			t.Errorf("unexpected unit rel_path %q", u.RelPath)
		}
	}
	if len(committer.calls) != 1 {
		t.Fatalf("committer was called %d times, want 1 (Album2 only)", len(committer.calls))
	}
	if committer.calls[0].directory != "Artist/Album2" {
		t.Errorf("committer was called for %q, want Artist/Album2", committer.calls[0].directory)
	}
}

// Two releases by the same artist, each its own top-level directory under
// the walked source (the real scene-fixture shape /storage/test/solarr/
// music/ itself has for this exact artist) -- todo 4.11's own detector
// groups them into one pack once the whole walk finishes, whatever each
// unit's own decision turned out to be (both QUEUE here, no embedded MBID).
func TestJob_DetectsAPackFromSiblingArtistAgreement(t *testing.T) {
	fx := newFixture(t,
		"Lamig Vu Linumudo-Cedak Tivilute-CDM-FLAC-1996-CHS/01.flac",
		"Lamig Vu Linumudo-The Mukaminu Rerer-SINGLE-16BIT-WEB-FLAC-2018-FLACED/01.flac",
		"Vutu Doci-The Sezo Siluko-Remastered-24BIT-WEB-FLAC-2018-TiMES/01.flac",
	)

	job := fx.job(t, 0.90)
	if err := fx.run(t, job, importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	sessions := fx.sessions()
	done, err := sessions.List(t.Context(), library.ImportDone, false)
	if err != nil || len(done) != 1 {
		t.Fatalf("List: %v, %+v", err, done)
	}
	units, err := sessions.ListUnits(t.Context(), done[0].ID)
	if err != nil || len(units) != 3 {
		t.Fatalf("ListUnits: %v, %+v", err, units)
	}

	packs := library.NewPacks(fx.store)
	page, err := packs.ListPage(t.Context(), 0, 10)
	if err != nil {
		t.Fatalf("ListPage: %v", err)
	}
	if len(page) != 1 {
		t.Fatalf("packs = %+v, want exactly 1 (Weird Al only, not Vutu Doci)", page)
	}
	if page[0].Kind != library.PackDiscography || page[0].MemberCount != 2 {
		t.Errorf("pack = %+v, want DISCOGRAPHY with 2 members", page[0])
	}

	var soloUnit library.Unit
	packedCount := 0
	for _, u := range units {
		if u.PackID != nil {
			packedCount++
			if *u.PackID != page[0].ID {
				t.Errorf("unit %d PackID = %d, want %d", u.ID, *u.PackID, page[0].ID)
			}
		} else if strings.Contains(u.RelPath, "Vutu Doci") {
			soloUnit = u
		}
	}
	if packedCount != 2 {
		t.Errorf("packedCount = %d, want 2", packedCount)
	}
	if soloUnit.ID == 0 {
		t.Error("Vutu Doci's own unit was not found unpacked")
	}
}

// An adoption session (an existing, already-organised library) never
// triggers pack detection, even when its own units would otherwise agree by
// artist -- an established catalogue is not "one source, many works"
// (private/questions.md).
func TestJob_SkipsPackDetectionForAdoption(t *testing.T) {
	fx := newFixture(t,
		"Lamig Vu Linumudo-Cedak Tivilute-CDM-FLAC-1996-CHS/01.flac",
		"Lamig Vu Linumudo-The Mukaminu Rerer-SINGLE-16BIT-WEB-FLAC-2018-FLACED/01.flac",
	)

	job := fx.job(t, 0.90)
	if err := fx.run(t, job, importjob.Payload{SourcePath: root, Origin: library.ImportOriginAdoption}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	page, err := library.NewPacks(fx.store).ListPage(t.Context(), 0, 10)
	if err != nil {
		t.Fatalf("ListPage: %v", err)
	}
	if len(page) != 0 {
		t.Errorf("packs = %+v, want none for an adoption session", page)
	}
}

// A watcher's import of a folder must not absorb the tracked download's own import of it, which carries the link.
func TestActionKeyOf_ATrackedDownloadHasItsOwnKey(t *testing.T) {
	id := int64(7)
	watched := importjob.ActionKeyOf(importjob.Payload{SourcePath: "/a", Origin: library.ImportOriginWatched})
	tracked := importjob.ActionKeyOf(importjob.Payload{SourcePath: "/a", Origin: library.ImportOriginAcquisition, AcquisitionID: &id})
	if watched == tracked {
		t.Errorf("the watched and the tracked import of one folder share the key %q", watched)
	}
}

// A preview must not absorb the real import of the same folder, or the real one silently never runs.
func TestActionKeyOf_APreviewDoesNotAbsorbARealImport(t *testing.T) {
	preview := importjob.ActionKeyOf(importjob.Payload{SourcePath: "/a", Preview: true})
	whole := importjob.ActionKeyOf(importjob.Payload{SourcePath: "/a"})
	again := importjob.ActionKeyOf(importjob.Payload{SourcePath: "/a", CategoryID: new(int64)})
	if preview == whole {
		t.Errorf("a preview and a real import of one folder share the key %q", whole)
	}
	if whole != again {
		t.Errorf("two real imports of one folder have keys %q and %q, want them to fold", whole, again)
	}
}

// The folder watcher leaves a folder to the download that is still being followed.
func TestJob_AWatchedFolderOfATrackedDownloadIsLeftToIt(t *testing.T) {
	fx := newFixture(t, "Artist/Album/01.flac")
	job := importjob.NewJob(importjob.Config{
		FS: fx.fsys, Sessions: library.NewImportSessions(fx.store), Policy: fixedPolicy(0.90),
		Importers: musicImporters(fx.tool, nil, nil), Unassigned: "music", Packs: library.NewPacks(fx.store), Clock: fx.clock,
		Logger:  slog.New(slog.DiscardHandler),
		Tracked: func(context.Context, string) (int64, bool) { return 9, true },
	})
	if err := fx.run(t, job, importjob.Payload{SourcePath: root, Origin: library.ImportOriginWatched}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	for _, state := range []string{library.ImportInspecting, library.ImportDone} {
		if sessions, err := fx.sessions().List(t.Context(), state, true); err != nil || len(sessions) != 0 {
			t.Errorf("%s sessions = %+v (%v), want none: the tracked download imports this folder", state, sessions, err)
		}
	}
	if err := fx.run(t, job, importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual}); err != nil {
		t.Fatalf("manual Run: %v", err)
	}
	if done, err := fx.sessions().List(t.Context(), library.ImportDone, true); err != nil || len(done) != 1 {
		t.Errorf("done sessions = %+v (%v), want the person's own import to run", done, err)
	}
}

func TestActionKeyFor_IsPerSourcePath(t *testing.T) {
	if importjob.ActionKeyFor("/a") == importjob.ActionKeyFor("/b") {
		t.Error("ActionKeyFor gave the same key for two different source paths")
	}
}

// A download whose files carry no usable tags at all is exactly what the
// fingerprint rung exists for: without it the unit is held for a human.
func TestJob_FingerprintIdentifiesAUnitNoTagCouldName(t *testing.T) {
	fx := newFixture(t, "Unknown/01.flac", "Unknown/02.flac")
	fx.tool.chromaprint = "AQADtE"
	lookup := &fakeAcoustID{enabled: true, matches: []acoustid.Match{
		{Score: 0.98, ReleaseGroupMBIDs: []string{releaseGroupMBID}},
	}}

	job := fx.jobWithAcoustID(t, 0.90, lookup)
	if err := fx.run(t, job, importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	sessions := fx.sessions()
	list, err := sessions.List(t.Context(), library.ImportDone, false)
	if err != nil || len(list) != 1 {
		t.Fatalf("sessions = %+v (err %v), want one done session", list, err)
	}
	units, err := sessions.ListUnits(t.Context(), list[0].ID)
	if err != nil {
		t.Fatalf("ListUnits: %v", err)
	}
	if len(units) != 1 || units[0].Decision != library.UnitCommit {
		t.Fatalf("units = %+v, want one COMMIT identified by fingerprint", units)
	}
	if lookup.calls == 0 || len(fx.tool.fingerprinted) == 0 {
		t.Errorf("lookup calls = %d, fingerprinted = %v, want the rung to have run", lookup.calls, fx.tool.fingerprinted)
	}
}

// Without a key the rung is off, and nothing decodes audio for a lookup that
// cannot happen -- the unit is simply held, as it was before the rung existed.
func TestJob_NoAcoustIDKeyMeansNoFingerprinting(t *testing.T) {
	fx := newFixture(t, "Unknown/01.flac", "Unknown/02.flac")
	lookup := &fakeAcoustID{enabled: false}

	job := fx.jobWithAcoustID(t, 0.90, lookup)
	if err := fx.run(t, job, importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if lookup.calls != 0 || len(fx.tool.fingerprinted) != 0 {
		t.Errorf("lookup calls = %d, fingerprinted = %v, want neither", lookup.calls, fx.tool.fingerprinted)
	}
}

// Preview holds a unit that would otherwise have committed outright: the same
// fixture as TestJob_IdentifiesAndCommitsAConfidentUnit, whose embedded MBIDs
// clear any real threshold, so a QUEUE here can only be preview's own doing.
func TestJob_PreviewHoldsEvenAConfidentUnit(t *testing.T) {
	fx := newFixture(t, "Artist/Album/01.flac", "Artist/Album/02.flac")
	fx.tool.byPath[filepath.Join(root, "Artist/Album/01.flac")] =
		mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}
	fx.tool.byPath[filepath.Join(root, "Artist/Album/02.flac")] =
		mediatool.Tags{"musicbrainz_releasegroupid": releaseGroupMBID}

	job := fx.job(t, 0.90)
	payload := importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual, Preview: true}
	if err := fx.run(t, job, payload); err != nil {
		t.Fatalf("Run: %v", err)
	}

	sessions := fx.sessions()
	list, err := sessions.List(t.Context(), library.ImportDone, false)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("got %d done sessions, want 1", len(list))
	}
	if list[0].UnitsQueued != 1 || list[0].UnitsCommitted != 0 {
		t.Errorf("counts = queued=%d committed=%d, want 1/0", list[0].UnitsQueued, list[0].UnitsCommitted)
	}

	units, err := sessions.ListUnits(t.Context(), list[0].ID)
	if err != nil {
		t.Fatalf("ListUnits: %v", err)
	}
	if len(units) != 1 || units[0].Decision != library.UnitQueue {
		t.Fatalf("units = %+v, want one QUEUE", units)
	}
	// Said plainly, so the screen does not imply IDENTIFY was unsure.
	if units[0].Reason != batch.ReasonPreview {
		t.Errorf("Reason = %q, want %q", units[0].Reason, batch.ReasonPreview)
	}
	// Held, not blinded: the candidate is still there for the commit to use.
	if units[0].CandidatesJSON == "" {
		t.Error("the held unit carries no candidates, so nothing could commit it later")
	}
}

// An archive is a folder (ADR-49): a download that is only a zip is opened into the workspace and its contents are
// inspected as one session, never the "nothing found" a bare archive used to give.
func TestJob_ImportsTheContentsOfAnArchiveLikeAFolder(t *testing.T) {
	fx := newFixture(t)
	var packed bytes.Buffer
	writer := zip.NewWriter(&packed)
	for _, name := range []string{"01 One.flac", "02 Two.flac"} {
		member, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		noise := make([]byte, 200*1024)
		if _, err := rand.Read(noise); err != nil {
			t.Fatal(err)
		}
		if _, err := member.Write(noise); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	archivePath := filepath.Join(root, "Artist - Album.zip")
	file, err := fx.fsys.Create(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write(packed.Bytes()); err != nil {
		t.Fatal(err)
	}
	_ = file.Close()

	job := importjob.NewJob(importjob.Config{
		FS: fx.fsys, Sessions: fx.sessions(), Policy: fixedPolicy(0.90), Importers: musicImporters(fx.tool, nil, nil), Unassigned: "music", Packs: library.NewPacks(fx.store),
		Workspace: "/workspace", ArchiveLimits: testArchiveLimits(), Clock: fx.clock, Logger: slog.New(slog.DiscardHandler),
	})
	if err := fx.run(t, job, importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	done, err := fx.sessions().List(t.Context(), library.ImportDone, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(done) != 1 || !strings.HasPrefix(done[0].SourcePath, "/workspace/") {
		t.Fatalf("sessions = %+v, want one over the workspace", done)
	}
	units, err := fx.sessions().ListUnits(t.Context(), done[0].ID)
	if err != nil || len(units) != 1 || units[0].FileCount != 2 {
		t.Fatalf("units = %+v, %v; want one unit of the archive's two tracks", units, err)
	}
	// Held for review, so the files stay readable; the source archive is untouched.
	if _, err := fx.fsys.Stat(filepath.Join(done[0].SourcePath, units[0].RelPath, "01 One.flac")); err != nil {
		t.Errorf("a held unit's file is gone: %v", err)
	}
	if _, err := fx.fsys.Stat(archivePath); err != nil {
		t.Errorf("the source archive was touched: %v", err)
	}

	// Importing the source again must not wipe the workspace the held unit still reads from.
	marker := filepath.Join(done[0].SourcePath, "kept.txt")
	if f, err := fx.fsys.Create(marker); err != nil {
		t.Fatal(err)
	} else {
		_ = f.Close()
	}
	if err := fx.run(t, job, importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual}); err != nil {
		t.Fatalf("second Run: %v", err)
	}
	if _, err := fx.fsys.Stat(filepath.Join(done[0].SourcePath, units[0].RelPath, "01 One.flac")); err != nil {
		t.Errorf("a second import wiped the held unit's file: %v", err)
	}
	if _, err := fx.fsys.Stat(marker); err != nil {
		t.Errorf("a second import cleared the workspace: %v", err)
	}
}

// testArchiveLimits is the shipped limits without the free-space margin, which an in-memory filesystem cannot report.
func testArchiveLimits() archive.Limits {
	limits := archive.DefaultLimits()
	limits.MinFreeBytes = 0
	return limits
}

// peekingImporter reads the session's units when the first batch reaches it, as the Import page would.
type peekingImporter struct {
	batch.Importer
	sessions library.ImportSessions
	seen     []library.Unit
	peeked   bool
}

func (p *peekingImporter) InspectTags(ctx context.Context, root string, relPaths []string) (inspect.TagGrouper, error) {
	return p.Importer.(batch.TagEvidence).InspectTags(ctx, root, relPaths)
}

func (p *peekingImporter) ImportBatch(ctx context.Context, request batch.Request) (batch.Result, error) {
	if !p.peeked {
		p.peeked = true
		p.seen, _ = p.sessions.ListUnits(ctx, request.SessionID)
	}
	return p.Importer.ImportBatch(ctx, request)
}

// Every folder is on the session as "identifying" before the first one is read for tags, and none is left behind.
func TestJob_ListsEveryFolderAsIdentifyingBeforeReadingAnyFile(t *testing.T) {
	fx := newFixture(t, "Artist/One/01.flac", "Artist/Two/01.flac", "Artist/Three/01.flac")
	peek := &peekingImporter{Importer: musicImporters(fx.tool, nil, nil)["music"], sessions: fx.sessions()}
	job := importjob.NewJob(importjob.Config{
		FS: fx.fsys, Sessions: fx.sessions(), Policy: fixedPolicy(0.9),
		Importers: map[string]batch.Importer{"music": peek}, Unassigned: "music", Packs: library.NewPacks(fx.store),
		Clock: fx.clock, Logger: slog.New(slog.DiscardHandler),
	})
	if err := fx.run(t, job, importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	identifying := 0
	for _, unit := range peek.seen {
		if unit.Reason == model.ReasonIdentifying {
			identifying++
		}
	}
	if identifying < 2 {
		t.Errorf("units marked identifying when the first batch arrived = %d of %d, want the folders still to come", identifying, len(peek.seen))
	}
	list, _ := fx.sessions().List(t.Context(), library.ImportDone, false)
	units, err := fx.sessions().ListUnits(t.Context(), list[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, unit := range units {
		if unit.Reason == model.ReasonIdentifying {
			t.Errorf("unit %q is still identifying after the run", unit.RelPath)
		}
	}
	if len(units) != 3 {
		t.Errorf("units after the run = %d, want 3", len(units))
	}
}

// namingImporter matches every unit below "Show" to work 5 by name and records what the name stage showed and handed on.
type namingImporter struct {
	sessions library.ImportSessions
	shown    *library.Unit
	names    map[string]int64
}

func (n *namingImporter) MatchUnits(_ context.Context, request batch.MatchRequest) []batch.UnitMatch {
	matches := make([]batch.UnitMatch, len(request.Units))
	for index, unit := range request.Units {
		if strings.HasPrefix(unit.Directory, "Show") {
			matches[index] = batch.UnitMatch{WorkID: 5, Confidence: 1}
		}
	}
	return matches
}

func (n *namingImporter) ImportBatch(ctx context.Context, request batch.Request) (batch.Result, error) {
	units, _ := n.sessions.ListUnits(ctx, request.SessionID)
	for _, unit := range units {
		if unit.Reason == model.ReasonIdentifying && strings.HasPrefix(unit.RelPath, "Show") && n.shown == nil {
			shown := unit
			n.shown = &shown
		}
	}
	result := batch.Result{Placements: make([]*library.Placement, len(request.Units))}
	for index, unit := range request.Units {
		if n.names == nil {
			n.names = map[string]int64{}
		}
		n.names[unit.Directory] = request.NameOf(index).WorkID
		result.Decisions = append(result.Decisions, library.UnitDecision{UnitID: request.UnitIDs[index], Decision: library.UnitCommit, Confidence: 1})
	}
	return result, nil
}

// A unit whose names match a work shows it while its files are still unread, and the importer is told what the names said.
func TestJob_ShowsTheNameMatchOfAFolderBeforeItsFilesAreIdentified(t *testing.T) {
	fx := newFixture(t, "Other/Season 1/e01.mkv", "Show/Season 1/e01.mkv")
	named := &namingImporter{sessions: fx.sessions()}
	catID := int64(7)
	if err := fx.store.Write(t.Context(), store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO work (id, media_type, canonical_title, sort_title, added_at, updated_at) VALUES (5, 'tv', 'A Show', 'a show', 0, 0)`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	job := importjob.NewJob(importjob.Config{
		FS: fx.fsys, Sessions: fx.sessions(), Policy: fixedPolicy(0.9),
		Importers: map[string]batch.Importer{"tv": named}, MediaTypeOf: func(int64) string { return "tv" },
		WorkTitle: func(context.Context, int64) (string, error) { return "A Show", nil },
		Packs:     library.NewPacks(fx.store), Clock: fx.clock, Logger: slog.New(slog.DiscardHandler),
	})
	if err := fx.run(t, job, importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual, CategoryID: &catID}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if named.shown == nil || named.shown.WorkID == nil || *named.shown.WorkID != 5 || !strings.Contains(named.shown.CandidatesJSON, "A Show") {
		t.Errorf("provisional unit while identifying = %+v, want work 5 titled A Show", named.shown)
	}
	for directory, workID := range named.names {
		if want := map[bool]int64{true: 5, false: 0}[strings.HasPrefix(directory, "Show")]; workID != want {
			t.Errorf("name match handed to the importer for %q = %d, want %d", directory, workID, want)
		}
	}
	if len(named.names) != 2 {
		t.Errorf("units imported = %v, want both", named.names)
	}
}

// filmImporter matches each loose film to a work of its own by name, and keeps which work each was handed as its name's.
type filmImporter struct{ names map[string]int64 }

func filmOf(unit inspect.Unit) int64 {
	return int64(unit.Media[0].RelPath[len("Film ")] - '0')
}

func (f *filmImporter) MatchUnits(_ context.Context, request batch.MatchRequest) []batch.UnitMatch {
	matches := make([]batch.UnitMatch, len(request.Units))
	for index, unit := range request.Units {
		matches[index] = batch.UnitMatch{External: &model.ExternalID{Provider: "tmdb", ExternalID: strconv.FormatInt(filmOf(unit), 10)}, Confidence: 1}
	}
	return matches
}

func (f *filmImporter) ImportBatch(_ context.Context, request batch.Request) (batch.Result, error) {
	result := batch.Result{Placements: make([]*library.Placement, len(request.Units))}
	for index, unit := range request.Units {
		if external := request.NameOf(index).External; external != nil {
			f.names[unit.Media[0].RelPath], _ = strconv.ParseInt(external.ExternalID, 10, 64)
		}
		result.Decisions = append(result.Decisions, library.UnitDecision{UnitID: request.UnitIDs[index], Decision: library.UnitCommit, Confidence: 1})
	}
	return result, nil
}

// Films lying loose in one folder are units of their own: each is told what its own name matched, not its neighbour's.
func TestJob_EachLooseFilmKeepsItsOwnNameMatch(t *testing.T) {
	fx := newFixture(t, "Film 1.mkv", "Film 2.mkv", "Film 3.mkv")
	films := &filmImporter{names: map[string]int64{}}
	catID := int64(7)
	job := importjob.NewJob(importjob.Config{
		FS: fx.fsys, Sessions: fx.sessions(), Policy: fixedPolicy(0.9),
		Importers: map[string]batch.Importer{"movie": films}, MediaTypeOf: func(int64) string { return "movie" },
		Packs: library.NewPacks(fx.store), Clock: fx.clock, Logger: slog.New(slog.DiscardHandler),
	})
	if err := fx.run(t, job, importjob.Payload{SourcePath: root, Origin: library.ImportOriginManual, CategoryID: &catID}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if want := map[string]int64{"Film 1.mkv": 1, "Film 2.mkv": 2, "Film 3.mkv": 3}; !maps.Equal(films.names, want) {
		t.Errorf("name matches handed on = %v, want %v", films.names, want)
	}
}
