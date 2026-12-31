package poll_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/acquiring/download"
	"github.com/makearr/Solarr/internal/acquiring/poll"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/storetest"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/migrations"
)

// fakeClient answers a canned list of downloads and records removals.
type fakeClient struct {
	download.Client
	downloads []download.Download
	status    download.QueueStatus
	removed   []string
	paused    []string
	resumed   []string
	// finishedFolder and finished are what FinishedFiles answers: a torrent's own folder and its complete files.
	finishedFolder string
	finished       []string
	// own is what OwnFiles answers: the files a download brought into a folder other downloads share.
	own []string
	// gatherTarget and gatherSources are what Gather answers: where a download laid down as several folders is collected.
	gatherTarget  string
	gatherSources []string
	// leaves says removal leaves the files on disk, as SABnzbd does for a finished job.
	leaves bool
	// removeErr fails every removal.
	removeErr error
	// retried and retryErr are what Retry was asked and answers.
	retried  []string
	retryErr error
}

func (f *fakeClient) Retry(_ context.Context, clientRef string) error {
	f.retried = append(f.retried, clientRef)
	return f.retryErr
}

func (f *fakeClient) LeavesFilesOnRemove() bool { return f.leaves }

func (f *fakeClient) Gather(context.Context, string) (string, []string, error) {
	return f.gatherTarget, f.gatherSources, nil
}

func (f *fakeClient) OwnFiles(context.Context, string) ([]string, error) { return f.own, nil }

func (f *fakeClient) FinishedFiles(context.Context, string) (string, []string, error) {
	return f.finishedFolder, f.finished, nil
}

func (f *fakeClient) Downloads(context.Context, string) ([]download.Download, error) {
	return f.downloads, nil
}

func (f *fakeClient) QueueStatus(context.Context) (download.QueueStatus, error) {
	return f.status, nil
}

func (f *fakeClient) Pause(_ context.Context, clientRefs []string) error {
	f.paused = append(f.paused, clientRefs...)
	return nil
}

func (f *fakeClient) Resume(_ context.Context, clientRefs []string) error {
	f.resumed = append(f.resumed, clientRefs...)
	return nil
}

func (f *fakeClient) Remove(_ context.Context, clientRef string, deleteFiles bool) error {
	if f.removeErr != nil {
		return f.removeErr
	}
	if deleteFiles {
		clientRef += "+files"
	}
	f.removed = append(f.removed, clientRef)
	return nil
}

type env struct {
	store *store.Store
	// driver replaces client in the job when a test needs a different capability set.
	driver       download.Client
	acquisitions library.Acquisitions
	sessions     library.ImportSessions
	blocklist    library.BlocklistStore
	fsys         *fsx.Mem
	clock        *clock.Fake
	client       *fakeClient
	removeDone   bool
	// blockDuplicates is the person's choice to blocklist a release the library holds already.
	blockDuplicates bool
	// importRunning is the download's import job being waiting or running.
	importRunning  bool
	seedRatio      float64
	seedMinutes    int
	seedBoth       bool
	maxSeedMinutes int
	stall          poll.StallRules
	imported       []string
	searched       []int64
	history        []string
	speeds         []string
	logger         *slog.Logger
	// recycled are the files tidying moved off the download folder; roots replaces the library folders.
	recycled []string
	roots    map[int64]string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	directory := t.TempDir()
	backups := filepath.Join(directory, "backups")
	if err := os.MkdirAll(backups, 0o755); err != nil {
		t.Fatal(err)
	}
	fake := clock.NewFakeAtEpoch()
	opened, err := storetest.Open(t, fake, store.Config{
		Name: "library", Path: filepath.Join(directory, "library.db"), Logger: slog.New(slog.DiscardHandler),
	})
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
	fsys := fsx.NewMem(fake)
	if err := fsys.MkdirAll("/downloads/complete/Heka-Zanuvode", 0o755); err != nil {
		t.Fatal(err)
	}
	return &env{
		store: opened, acquisitions: library.NewAcquisitions(opened), sessions: library.NewImportSessions(opened),
		blocklist: library.NewBlocklistStore(opened), fsys: fsys, clock: fake, client: &fakeClient{}, removeDone: true,
	}
}

func (e *env) job() *poll.Job { return e.jobWith(func(*poll.Config) {}) }

func (e *env) jobWith(change func(*poll.Config)) *poll.Job {
	var driver download.Client = e.client
	if e.driver != nil {
		driver = e.driver
	}
	config := poll.Config{
		Acquisitions: e.acquisitions, Sessions: e.sessions, Blocklist: e.blocklist, FS: e.fsys,
		BlocklistDuplicates: func() bool { return e.blockDuplicates },
		Physical:            library.NewPhysical(e.store), LibraryRoots: e.libraryRoots, Recycle: e.recycle,
		ImportRunning: func(context.Context, int64) bool { return e.importRunning },
		Clients: func(context.Context) (map[int64]poll.Client, error) {
			return map[int64]poll.Client{1: {Name: "Home SABnzbd", Client: driver, RemoveCompleted: e.removeDone, SeedRatio: e.seedRatio, SeedMinutes: e.seedMinutes, SeedBoth: e.seedBoth, MaxSeedMinutes: e.maxSeedMinutes,
				LocalPath: func(reported string) string { return reported }, Stall: e.stall}}, nil
		},
		DownloadFolders: func(context.Context) ([]string, error) { return []string{"/downloads"}, nil },
		Import: func(_ context.Context, _ library.Acquisition, localPath string, only []string) error {
			e.imported = append(e.imported, localPath)
			if only != nil {
				e.imported = append(e.imported, "only: "+strings.Join(only, ", "))
			}
			return nil
		},
		Search: func(_ context.Context, desiredItemID int64) error {
			e.searched = append(e.searched, desiredItemID)
			return nil
		},
		History: func(_ context.Context, kind download.HistoryKind, acquisition library.Acquisition, detail string) {
			e.history = append(e.history, fmt.Sprintf("%s %s %s", kind, acquisition.DownloadClientRef, detail))
		},
		Speed: func(_ context.Context, downloaderID, sizeBytes, seconds int64) {
			e.speeds = append(e.speeds, fmt.Sprintf("%d:%d:%d", downloaderID, sizeBytes, seconds))
		},
		Clock: e.clock, Logger: cmpLogger(e.logger),
	}
	change(&config)
	return poll.NewJob(config)
}

func cmpLogger(logger *slog.Logger) *slog.Logger {
	if logger != nil {
		return logger
	}
	return slog.New(slog.DiscardHandler)
}

func (e *env) run(t *testing.T) {
	t.Helper()
	if err := e.job().Run(t.Context(), jobs.Job{Type: poll.JobType}); err != nil {
		t.Fatalf("Run: %v", err)
	}
}

// send records one acquisition as dispatch does, for a wanted album.
func (e *env) send(t *testing.T, ref string) library.Acquisition {
	t.Helper()
	return e.sendSized(t, ref, 0)
}

func (e *env) sendSized(t *testing.T, ref string, sizeBytes int64) library.Acquisition {
	t.Helper()
	identity := library.NewIdentity(e.store)
	workIDs, err := identity.ResolveWorks(t.Context(), e.clock.Now(), []library.WorkLink{{
		Provider: "musicbrainz:release-group", ExternalID: "rg-" + ref, Confidence: 1,
		Work: library.WorkIdentity{MediaType: "music", CanonicalTitle: "Zanuvode " + ref},
	}})
	if err != nil {
		t.Fatal(err)
	}
	item, err := library.NewDesired(e.store).EnsureAlbumItem(t.Context(), library.AlbumRequest{
		WorkID: workIDs[0], CategoryID: 1, ProfileID: 1, Monitored: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	indexerID := int64(3)
	acquisition, err := e.acquisitions.Create(t.Context(), library.NewAcquisition{
		DesiredItemID: &item.ID, IndexerID: &indexerID, CandidateGUID: "guid-" + ref, CandidateTitle: "Heka - Zanuvode",
		DownloaderID: 1, DownloadClientRef: ref, Protocol: "usenet", State: poll.StateQueued,
		CreatedAt: 1, UpdatedAt: 1, ContentHash: "nzb:content-" + ref, SizeBytes: sizeBytes,
	})
	if err != nil {
		t.Fatal(err)
	}
	return acquisition
}

func (e *env) state(t *testing.T, id int64) library.Acquisition {
	t.Helper()
	acquisition, err := e.acquisitions.Get(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return acquisition
}

func TestPoll_FollowsADownloadToImporting(t *testing.T) {
	e := newEnv(t)
	sent := e.send(t, "nzo-1")

	e.client.downloads = []download.Download{{ClientRef: "nzo-1", Name: "Heka-Zanuvode", State: download.StateDownloading}}
	e.run(t)
	if got := e.state(t, sent.ID); got.State != poll.StateDownloading || got.ClientFingerprint != "client:Heka-Zanuvode" {
		t.Fatalf("after downloading: %s %q, want DOWNLOADING with the client's name recorded", got.State, got.ClientFingerprint)
	}

	e.client.downloads = []download.Download{{ClientRef: "nzo-1", Name: "Heka-Zanuvode", State: download.StateCompleted,
		Path: "/downloads/complete/Heka-Zanuvode"}}
	e.run(t)
	if got := e.state(t, sent.ID); got.State != poll.StateImporting || got.DownloadDir != "/downloads/complete/Heka-Zanuvode" {
		t.Errorf("after completion: %s %q, want IMPORTING from its folder", got.State, got.DownloadDir)
	}
	if !slices.Equal(e.imported, []string{"/downloads/complete/Heka-Zanuvode"}) {
		t.Errorf("imported %v, want exactly the reported folder", e.imported)
	}
}

// A client that names the one file of a single-file job means the job's folder, never the download folder itself.
func TestPoll_AFilePathMeansItsJobFolder(t *testing.T) {
	e := newEnv(t)
	sent := e.send(t, "nzo-1")
	if err := e.fsys.MkdirAll("/downloads/complete/Heka-Zanuvode", 0o755); err != nil {
		t.Fatal(err)
	}
	file, err := e.fsys.Create("/downloads/complete/Heka-Zanuvode/episode.mkv")
	if err != nil {
		t.Fatal(err)
	}
	_ = file.Close()
	e.client.downloads = []download.Download{{ClientRef: "nzo-1", Name: "x", State: download.StateCompleted,
		Path: "/downloads/complete/Heka-Zanuvode/episode.mkv"}}
	e.run(t)
	if got := e.state(t, sent.ID); got.State != poll.StateImporting || !slices.Equal(e.imported, []string{"/downloads/complete/Heka-Zanuvode"}) {
		t.Errorf("= %s, imported %v; want the job folder imported", got.State, e.imported)
	}
}

// A path outside every download folder is reported and never imported (ADR-14).
func TestPoll_RefusesAPathOutsideTheDownloadFolders(t *testing.T) {
	e := newEnv(t)
	sent := e.send(t, "nzo-1")
	if err := e.fsys.MkdirAll("/elsewhere/Heka-Zanuvode", 0o755); err != nil {
		t.Fatal(err)
	}
	e.client.downloads = []download.Download{{ClientRef: "nzo-1", Name: "x", State: download.StateCompleted,
		Path: "/elsewhere/Heka-Zanuvode"}}
	e.run(t)
	if got := e.state(t, sent.ID); got.State != poll.StateCompleted || got.LastError == "" || len(e.imported) != 0 {
		t.Errorf("= %s %q, imported %v; want COMPLETED with the reason and nothing imported", got.State, got.LastError, e.imported)
	}
}

// A client naming a whole download folder -- an empty name, "..", a mapping one level short -- has none of it imported.
func TestPoll_RefusesAWholeDownloadFolder(t *testing.T) {
	for _, reported := range []string{"/downloads", "/downloads/", "/downloads/complete/.."} {
		e := newEnv(t)
		sent := e.send(t, "nzo-1")
		if err := e.fsys.MkdirAll("/downloads/complete", 0o755); err != nil {
			t.Fatal(err)
		}
		e.client.downloads = []download.Download{{ClientRef: "nzo-1", Name: "x", State: download.StateCompleted, Path: reported}}
		e.run(t)
		if got := e.state(t, sent.ID); got.State != poll.StateCompleted || got.LastError == "" || len(e.imported) != 0 {
			t.Errorf("%q: = %s %q, imported %v; want COMPLETED with the reason and nothing imported", reported, got.State, got.LastError, e.imported)
		}
	}
}

// A failed download is blocklisted for 30 days, removed with its files, and the album searched again.
func TestPoll_AFailedDownloadIsBlocklistedAndSearchedAgain(t *testing.T) {
	e := newEnv(t)
	sent := e.send(t, "nzo-1")
	e.client.downloads = []download.Download{{ClientRef: "nzo-1", Name: "x", State: download.StateFailed, Error: "Repair failed"}}
	e.run(t)

	if got := e.state(t, sent.ID); got.State != poll.StateFailed || got.LastError != "Repair failed" {
		t.Errorf("= %s %q, want FAILED with the client's reason", got.State, got.LastError)
	}
	indexerID := int64(3)
	blocked, err := e.blocklist.IsBlocked(t.Context(), &indexerID, "guid-nzo-1", "", e.clock.Now().Unix())
	if err != nil || !blocked {
		t.Errorf("blocklisted = %v, %v; want the release blocked", blocked, err)
	}
	// The content too, so the same upload listed elsewhere is refused (section 10.11).
	if byContent, err := e.blocklist.IsBlocked(t.Context(), nil, "", "nzb:content-nzo-1", e.clock.Now().Unix()); err != nil || !byContent {
		t.Errorf("blocklisted by content = %v, %v; want blocked", byContent, err)
	}
	later := e.clock.Now().Add(31 * 24 * time.Hour).Unix()
	if still, _ := e.blocklist.IsBlocked(t.Context(), &indexerID, "guid-nzo-1", "", later); still {
		t.Error("still blocked after 31 days, want the automatic entry to expire")
	}
	if !slices.Equal(e.client.removed, []string{"nzo-1+files"}) || !slices.Equal(e.searched, []int64{*sent.DesiredItemID}) {
		t.Errorf("removed %v, searched %v; want removed with files and the album searched", e.client.removed, e.searched)
	}
	if want := []string{"download.failed nzo-1 Repair failed"}; !slices.Equal(e.history, want) {
		t.Errorf("history = %q, want %q", e.history, want)
	}
}

// A download that comes back after a gap is not removed later on the strength of the old gap.
func TestPoll_AReappearingDownloadForgetsItsGap(t *testing.T) {
	e := newEnv(t)
	sent := e.send(t, "nzo-1")
	e.run(t)
	e.clock.Advance(8 * time.Minute)
	e.client.downloads = []download.Download{{ClientRef: "nzo-1", Name: "nzo-1", State: download.StateDownloading}}
	e.run(t)
	e.client.downloads = nil
	e.clock.Advance(8 * time.Minute)
	e.run(t)
	if got := e.state(t, sent.ID); got.State == poll.StateFailed {
		t.Errorf("= %s, want the second gap to start its own clock", got.State)
	}
}

// A person removing a download is respected: failed, never sent again. Losing most at once is a
// client that lost its queue: nothing is concluded.
func TestPoll_VanishedAndMassVanished(t *testing.T) {
	e := newEnv(t)
	one := e.send(t, "nzo-1")
	e.run(t)
	if got := e.state(t, one.ID); got.State != poll.StateQueued {
		t.Fatalf("one unlisted poll: %s, want it left alone", got.State)
	}
	e.clock.Advance(11 * time.Minute)
	e.run(t)
	if got := e.state(t, one.ID); got.State != poll.StateFailed || len(e.searched) != 0 {
		t.Errorf("one vanished: %s, searched %v; want FAILED and no new search", got.State, e.searched)
	}
	if want := []string{"download.failed nzo-1 removed from the download client"}; !slices.Equal(e.history, want) {
		t.Errorf("history = %q, want %q", e.history, want)
	}

	f := newEnv(t)
	var sent []library.Acquisition
	for _, ref := range []string{"a", "b", "c", "d"} {
		sent = append(sent, f.send(t, ref))
	}
	f.client.downloads = []download.Download{{ClientRef: "a", Name: "a", State: download.StateDownloading}}
	f.run(t)
	for _, acquisition := range sent[1:] {
		if got := f.state(t, acquisition.ID); got.State != poll.StateQueued {
			t.Errorf("mass vanish: %s is %s, want untouched", acquisition.DownloadClientRef, got.State)
		}
	}
}

// A reference that later names another download, of another size, is a different download.
func TestPoll_AReusedReferenceIsNotAdopted(t *testing.T) {
	e := newEnv(t)
	sent := e.sendSized(t, "nzo-1", 1_000_000)
	e.client.downloads = []download.Download{{ClientRef: "nzo-1", Name: "Heka-Zanuvode", State: download.StateDownloading, SizeBytes: 1_000_000}}
	e.run(t)
	e.client.downloads = []download.Download{{ClientRef: "nzo-1", Name: "Something Else", State: download.StateCompleted, SizeBytes: 5_000_000,
		Path: "/downloads/complete/Heka-Zanuvode"}}
	e.run(t)
	if got := e.state(t, sent.ID); got.State != poll.StateFailed || len(e.imported) != 0 {
		t.Errorf("= %s, imported %v; want FAILED and nothing imported", got.State, e.imported)
	}
}

// A job renamed in the client keeps its size: it is still the same download, under its new name.
func TestPoll_ARenamedJobOfTheSameSizeIsFollowed(t *testing.T) {
	e := newEnv(t)
	sent := e.sendSized(t, "nzo-1", 1_000_000)
	e.client.downloads = []download.Download{{ClientRef: "nzo-1", Name: "Heka-Zanuvode", State: download.StateDownloading, SizeBytes: 1_000_000}}
	e.run(t)
	e.client.downloads = []download.Download{{ClientRef: "nzo-1", Name: "Heka Zanuvode renamed", State: download.StateDownloading, SizeBytes: 1_010_000}}
	e.run(t)
	if got := e.state(t, sent.ID); got.State != poll.StateDownloading || got.ClientFingerprint != "client:Heka Zanuvode renamed" {
		t.Errorf("= %s %q, want DOWNLOADING under the new name", got.State, got.ClientFingerprint)
	}
}

// SABnzbd names a job only once its NZB is fetched; the fingerprint waits for that name.
func TestPoll_TheFingerprintWaitsForTheClientsName(t *testing.T) {
	e := newEnv(t)
	sent := e.send(t, "nzo-1")
	e.client.downloads = []download.Download{{ClientRef: "nzo-1", State: download.StateQueued}}
	e.run(t)
	e.client.downloads = []download.Download{{ClientRef: "nzo-1", Name: "Heka-Zanuvode", State: download.StateDownloading}}
	e.run(t)
	if got := e.state(t, sent.ID); got.State != poll.StateDownloading || got.ClientFingerprint != "client:Heka-Zanuvode" {
		t.Errorf("= %s %q, want DOWNLOADING fingerprinted by the real name", got.State, got.ClientFingerprint)
	}
}

// finishImport starts an import session for the acquisition and finishes it with its one unit decided as given.
func (e *env) finishImport(t *testing.T, acquisition library.Acquisition, placed bool, decision string) (sessionID, unitID int64) {
	t.Helper()
	sessionID, err := e.sessions.Create(t.Context(), library.NewSession{
		SourcePath: "/downloads/complete/Heka-Zanuvode", Origin: library.ImportOriginAcquisition,
		AcquisitionID: &acquisition.ID, Threshold: 0.9, StartedAt: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	units, err := e.sessions.AddUnits(t.Context(), sessionID, []library.NewUnit{{RelPath: ".", Shape: library.UnitSet, FileCount: 1, EvidenceJSON: "{}"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.sessions.SetUnitDecisions(t.Context(), sessionID, []library.UnitDecision{{UnitID: units[0], Decision: decision}}); err != nil {
		t.Fatal(err)
	}
	if placed {
		e.placeLater(t, acquisition, units[0])
	}
	if err := e.sessions.Finish(t.Context(), sessionID, library.ImportDone, 3, ""); err != nil {
		t.Fatal(err)
	}
	if err := e.acquisitions.SetState(t.Context(), acquisition.ID, poll.StateImporting, "", 3); err != nil {
		t.Fatal(err)
	}
	return sessionID, units[0]
}

// placeLater records the unit placed into the album the acquisition was grabbed for, as an import or its retry does.
func (e *env) placeLater(t *testing.T, acquisition library.Acquisition, unitID int64) {
	t.Helper()
	item, err := library.NewDesired(e.store).Get(t.Context(), *acquisition.DesiredItemID)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.sessions.RecordPlacement(t.Context(), unitID, library.Placement{WorkID: item.WorkID}); err != nil {
		t.Fatal(err)
	}
}

// RARs plus a sample are two sessions of one download: the second finding only a sample must not undo the first.
func TestPoll_AnArchiveAndItsLooseFilesAreJudgedTogether(t *testing.T) {
	e := newEnv(t)
	sent := e.send(t, "nzo-1")
	e.finishImport(t, sent, true, library.UnitCommit)
	e.finishImport(t, sent, false, library.UnitSkip)
	e.run(t)
	if got := e.state(t, sent.ID); got.State != poll.StateCleaned {
		t.Errorf("= %s, want CLEANED, not failed for the second session's nothing", got.State)
	}
}

// A session still running holds the verdict back, even though another one of the download is over.
func TestPoll_ADownloadWithAnUnfinishedSessionIsNotJudged(t *testing.T) {
	e := newEnv(t)
	sent := e.send(t, "nzo-1")
	e.finishImport(t, sent, false, library.UnitSkip)
	if _, err := e.sessions.Create(t.Context(), library.NewSession{
		SourcePath: "/downloads/complete/Heka-Zanuvode", Origin: library.ImportOriginAcquisition,
		AcquisitionID: &sent.ID, Threshold: 0.9, StartedAt: 4,
	}); err != nil {
		t.Fatal(err)
	}
	e.run(t)
	if got := e.state(t, sent.ID); got.State != poll.StateImporting {
		t.Errorf("= %s, want IMPORTING while one of its sessions is unfinished", got.State)
	}
}

// Between the two sessions the job is still running: the first alone is not judged.
func TestPoll_AnImportStillRunningIsNotJudged(t *testing.T) {
	e := newEnv(t)
	sent := e.send(t, "nzo-1")
	e.finishImport(t, sent, false, library.UnitSkip)
	e.importRunning = true
	e.run(t)
	if got := e.state(t, sent.ID); got.State != poll.StateImporting {
		t.Errorf("= %s, want IMPORTING while the import job runs", got.State)
	}
}

func TestPoll_AFinishedImportIsCleanedUp(t *testing.T) {
	for _, removeDone := range []bool{true, false} {
		e := newEnv(t)
		e.removeDone = removeDone
		sent := e.send(t, "nzo-1")
		e.finishImport(t, sent, true, library.UnitCommit)
		e.run(t)
		want, wantRemoved := poll.StateCleaned, []string{"nzo-1+files"}
		if !removeDone {
			want, wantRemoved = poll.StateImported, nil
		}
		if got := e.state(t, sent.ID); got.State != want || !slices.Equal(e.client.removed, wantRemoved) {
			t.Errorf("remove completed %v: %s, removed %v; want %s, %v", removeDone, got.State, e.client.removed, want, wantRemoved)
		}
		if wantHistory := []string{"download.imported nzo-1 "}; !slices.Equal(e.history, wantHistory) {
			t.Errorf("history = %q, want %q", e.history, wantHistory)
		}
	}
}

// With a seed goal the imported torrent stays in the client until it has shared enough, then goes with its files.
// Both limits wait for the slower one; the hard stop ends the wait whatever was reached.
func TestPoll_SeedingConditionAndHardStop(t *testing.T) {
	seeding := func(ratio float64, seconds int64) []download.Download {
		return []download.Download{{ClientRef: "nzo-1", Name: "Heka-Zanuvode", State: download.StateCompleted, Ratio: ratio, SeedingSeconds: seconds}}
	}
	for name, step := range map[string]struct {
		both      bool
		max       int
		downloads []download.Download
		state     string
	}{
		"both: only the ratio":         {true, 0, seeding(1.2, 600), poll.StateImported},
		"both: only the time":          {true, 0, seeding(0.1, 90*60), poll.StateImported},
		"both: ratio and time":         {true, 0, seeding(1.2, 90*60), poll.StateCleaned},
		"both: hard stop before ratio": {true, 120, seeding(0.1, 130*60), poll.StateCleaned},
		"either: ratio":                {false, 0, seeding(1.2, 600), poll.StateCleaned},
		"hard stop not yet reached":    {true, 120, seeding(0.1, 90*60), poll.StateImported},
	} {
		e := newEnv(t)
		e.seedRatio, e.seedMinutes, e.seedBoth, e.maxSeedMinutes = 1, 60, step.both, step.max
		sent := e.send(t, "nzo-1")
		e.finishImport(t, sent, true, library.UnitCommit)
		e.run(t)
		e.client.downloads = step.downloads
		e.run(t)
		if got := e.state(t, sent.ID); got.State != step.state {
			t.Errorf("%s: %s, want %s", name, got.State, step.state)
		}
	}
}

func TestPoll_AnImportedTorrentSeedsUntilItsGoalIsMet(t *testing.T) {
	seeding := func(ratio float64, seconds int64) []download.Download {
		return []download.Download{{ClientRef: "nzo-1", Name: "Heka-Zanuvode", State: download.StateCompleted, Ratio: ratio, SeedingSeconds: seconds}}
	}
	for name, step := range map[string]struct {
		downloads []download.Download
		removed   []string
		state     string
	}{
		"below both limits":   {seeding(0.5, 600), nil, poll.StateImported},
		"ratio reached":       {seeding(1.2, 600), []string{"nzo-1+files"}, poll.StateCleaned},
		"time reached":        {seeding(0.1, 90*60), []string{"nzo-1+files"}, poll.StateCleaned},
		"removed by a person": {nil, nil, poll.StateCleaned},
	} {
		e := newEnv(t)
		e.seedRatio, e.seedMinutes = 1, 60
		sent := e.send(t, "nzo-1")
		e.finishImport(t, sent, true, library.UnitCommit)
		e.run(t)
		if got := e.state(t, sent.ID); got.State != poll.StateImported || len(e.client.removed) != 0 {
			t.Fatalf("%s: right after the import: %s, removed %v; want it kept to seed", name, got.State, e.client.removed)
		}
		e.client.downloads = step.downloads
		e.run(t)
		if step.downloads == nil {
			// One poll that does not list it proves nothing: a client restarting answers the same.
			if got := e.state(t, sent.ID); got.State != poll.StateImported {
				t.Fatalf("%s: after one unlisted poll: %s, want it kept", name, got.State)
			}
			e.clock.Advance(11 * time.Minute)
			e.run(t)
		}
		if got := e.state(t, sent.ID); got.State != step.state || !slices.Equal(e.client.removed, step.removed) {
			t.Errorf("%s: %s, removed %v; want %s, %v", name, got.State, e.client.removed, step.state, step.removed)
		}
	}
}

// A unit that failed to place was never identified into the library, so the client keeps the files (Invariant 74).
func TestPoll_ADownloadWithAFailedUnitKeepsItsFiles(t *testing.T) {
	for name, seed := range map[string]float64{"no seed goal": 0, "seed goal met": 1} {
		e := newEnv(t)
		e.seedRatio = seed
		sent := e.send(t, "nzo-1")
		e.finishImport(t, sent, false, library.UnitFailed)
		e.finishImport(t, sent, true, library.UnitCommit)
		e.run(t)
		e.client.downloads = []download.Download{{ClientRef: "nzo-1", Name: "Heka-Zanuvode", State: download.StateCompleted, Ratio: 2}}
		e.run(t)
		if got := e.state(t, sent.ID); got.State != poll.StateImported || len(e.client.removed) != 0 {
			t.Errorf("%s: %s, removed %v; want IMPORTED with nothing removed", name, got.State, e.client.removed)
		}
	}
}

// A unit no library took, or one taken for a sample, is not judged worthless: the client keeps the files (Invariant 74).
func TestPoll_ADownloadWithAUnitNoLibraryTookKeepsItsFiles(t *testing.T) {
	for _, reason := range []string{library.UnitReasonNoLibraryFits, library.UnitReasonTooSmall} {
		e := newEnv(t)
		sent := e.send(t, "nzo-1")
		sessionID, unitID := e.finishImport(t, sent, false, library.UnitSkip)
		skipped := library.UnitDecision{UnitID: unitID, Decision: library.UnitSkip, Reason: reason}
		if err := e.sessions.SetUnitDecisions(t.Context(), sessionID, []library.UnitDecision{skipped}); err != nil {
			t.Fatal(err)
		}
		e.finishImport(t, sent, true, library.UnitCommit)
		e.run(t)
		if got := e.state(t, sent.ID); got.State != poll.StateImported || len(e.client.removed) != 0 {
			t.Errorf("%s: %s, removed %v; want IMPORTED with nothing removed", reason, got.State, e.client.removed)
		}
	}
}

func TestPoll_AnImportWaitingForAPersonWaits(t *testing.T) {
	e := newEnv(t)
	sent := e.send(t, "nzo-1")
	e.finishImport(t, sent, false, library.UnitQueue)
	e.run(t)
	if got := e.state(t, sent.ID); got.State != poll.StateImporting || got.LastError == "" || len(e.client.removed) != 0 {
		t.Errorf("= %s %q, removed %v; want IMPORTING, waiting, nothing removed", got.State, got.LastError, e.client.removed)
	}
	if len(e.history) != 0 {
		t.Errorf("history = %q, want nothing until the import finishes", e.history)
	}
}

// Committed but never placed (no root had room) is the library's failure, not the release's: the download is kept,
// not blocklisted, until the import retry places it (user, 2026-10-24).
func TestPoll_AnImportItsLibraryCouldNotTakeIsKeptUntilPlaced(t *testing.T) {
	e := newEnv(t)
	sent := e.send(t, "nzo-1")
	_, unitID := e.finishImport(t, sent, false, library.UnitCommit)
	e.run(t)
	if got := e.state(t, sent.ID); got.State != poll.StateImporting || got.LastError != poll.WaitingForRoom || !poll.Held(got) {
		t.Errorf("= %s %q, want IMPORTING waiting for room", got.State, got.LastError)
	}
	if len(e.client.removed) != 0 || len(e.searched) != 0 || len(e.history) != 0 {
		t.Errorf("removed %v, searched %v, history %q; want the download kept as it is", e.client.removed, e.searched, e.history)
	}
	indexerID := int64(3)
	if blocked, err := e.blocklist.IsBlocked(t.Context(), &indexerID, "guid-nzo-1", "", e.clock.Now().Unix()); err != nil || blocked {
		t.Errorf("blocklisted = %v, %v; want the release left alone", blocked, err)
	}

	e.placeLater(t, sent, unitID)
	e.run(t)
	if got := e.state(t, sent.ID); got.State != poll.StateCleaned || !slices.Equal(e.client.removed, []string{"nzo-1+files"}) {
		t.Errorf("after the retry placed it: %s, removed %v; want CLEANED", got.State, e.client.removed)
	}
}

// A placement that failed in the library (EIO, permissions) is not the release's fault: kept and not blocklisted.
func TestPoll_APlacementErrorKeepsTheDownloadAndDoesNotBlocklist(t *testing.T) {
	e := newEnv(t)
	sent := e.send(t, "nzo-1")
	sessionID, _ := e.finishImport(t, sent, false, library.UnitSkip)
	if err := e.sessions.Finish(t.Context(), sessionID, library.ImportFailed, 4, "rename: input/output error"); err != nil {
		t.Fatal(err)
	}
	e.run(t)
	if got := e.state(t, sent.ID); got.State != poll.StateImporting || got.LastError != "the library could not place it: rename: input/output error" {
		t.Errorf("= %s %q, want IMPORTING with the real error", got.State, got.LastError)
	}
	if len(e.client.removed) != 0 || len(e.searched) != 0 {
		t.Errorf("removed %v, searched %v; want the download kept", e.client.removed, e.searched)
	}
	indexerID := int64(3)
	if blocked, err := e.blocklist.IsBlocked(t.Context(), &indexerID, "guid-nzo-1", "", e.clock.Now().Unix()); err != nil || blocked {
		t.Errorf("blocklisted = %v, %v; want the release left alone", blocked, err)
	}
}

// The library failing to place a download is often transient: the import runs again, but only once per half hour.
func TestPoll_AFailedPlacementIsRetriedAtMostEveryHalfHour(t *testing.T) {
	e := newEnv(t)
	sent := e.send(t, "nzo-1")
	sessionID, _ := e.finishImport(t, sent, false, library.UnitSkip)
	if err := e.sessions.Finish(t.Context(), sessionID, library.ImportFailed, 4, "rename: input/output error"); err != nil {
		t.Fatal(err)
	}
	if err := e.acquisitions.SetPath(t.Context(), sent.ID, "/downloads/Album", e.clock.Now().Unix()); err != nil {
		t.Fatal(err)
	}
	e.run(t)
	started := len(e.imported)
	e.clock.Advance(10 * time.Minute)
	e.run(t)
	if len(e.imported) != started {
		t.Fatalf("imports = %v, want no retry after 10 minutes", e.imported)
	}
	e.clock.Advance(25 * time.Minute)
	e.run(t)
	if len(e.imported) != started+1 {
		t.Errorf("imports = %v, want one retry after 35 minutes", e.imported)
	}
	e.clock.Advance(10 * time.Minute)
	e.run(t)
	if len(e.imported) != started+1 {
		t.Errorf("imports = %v, want the next retry half an hour after the last", e.imported)
	}
}

// One unit placed while another waits for a person: the download still holds the waiting unit's files (Invariants 74, 79).
func TestPoll_APlacedUnitDoesNotCleanUpADownloadWithAUnitStillWaiting(t *testing.T) {
	e := newEnv(t)
	sent := e.send(t, "nzo-1")
	sessionID, _ := e.finishImport(t, sent, true, library.UnitCommit)
	units, err := e.sessions.AddUnits(t.Context(), sessionID, []library.NewUnit{{RelPath: "Disc 2", Shape: library.UnitSet, FileCount: 1, EvidenceJSON: "{}"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.sessions.SetUnitDecisions(t.Context(), sessionID, []library.UnitDecision{{UnitID: units[0], Decision: library.UnitQueue}}); err != nil {
		t.Fatal(err)
	}
	e.run(t)
	if got := e.state(t, sent.ID); got.State != poll.StateImporting || got.LastError != poll.WaitingForReview || len(e.client.removed) != 0 {
		t.Errorf("= %s %q, removed %v; want IMPORTING waiting for review, nothing removed", got.State, got.LastError, e.client.removed)
	}
}

// A release whose every unit was skipped (nothing new, blocked content) brought nothing usable: failed and searched again.
func TestPoll_AnImportThatBroughtNothingUsableFails(t *testing.T) {
	e := newEnv(t)
	sent := e.send(t, "nzo-1")
	e.finishImport(t, sent, false, library.UnitSkip)
	e.run(t)
	if got := e.state(t, sent.ID); got.State != poll.StateFailed || len(e.searched) != 1 {
		t.Errorf("= %s, searched %v; want FAILED and searched again", got.State, e.searched)
	}
}

// A release whose every file duplicates one the library holds is failed; only the person's choice blocklists it and
// searches again, since a search would find the same release.
func TestPoll_ADuplicateIsBlocklistedOnlyWhenThePersonAsked(t *testing.T) {
	for _, blocklist := range []bool{false, true} {
		e := newEnv(t)
		e.blockDuplicates = blocklist
		sent := e.send(t, "nzo-1")
		sessionID, unitID := e.finishImport(t, sent, false, library.UnitSkip)
		if err := e.sessions.SetUnitDecisions(t.Context(), sessionID, []library.UnitDecision{{UnitID: unitID, Decision: library.UnitSkip, Reason: library.UnitReasonDuplicate}}); err != nil {
			t.Fatal(err)
		}
		e.run(t)
		indexerID := int64(3)
		blocked, err := e.blocklist.IsBlocked(t.Context(), &indexerID, "guid-nzo-1", "", e.clock.Now().Unix())
		if got := e.state(t, sent.ID); got.State != poll.StateFailed || err != nil || blocked != blocklist || (len(e.searched) == 1) != blocklist ||
			!slices.Equal(e.client.removed, []string{"nzo-1+files"}) {
			t.Errorf("blocklist %v: = %s, blocked %v (%v), searched %v, removed %v", blocklist, got.State, blocked, err, e.searched, e.client.removed)
		}
	}
}

// A release that named no format and whose probed files meet no profile is blocklisted, with that said, and the next one is grabbed.
func TestPoll_AReleaseWhoseProbedFilesMeetNoProfileIsBlocklistedAndSearchedAgain(t *testing.T) {
	e := newEnv(t)
	sent := e.send(t, "nzo-1")
	sessionID, unitID := e.finishImport(t, sent, false, library.UnitSkip)
	if err := e.sessions.SetUnitDecisions(t.Context(), sessionID, []library.UnitDecision{{UnitID: unitID, Decision: library.UnitSkip, Reason: library.UnitReasonBelowProfile}}); err != nil {
		t.Fatal(err)
	}
	e.run(t)
	indexerID := int64(3)
	blocked, err := e.blocklist.IsBlocked(t.Context(), &indexerID, "guid-nzo-1", "", e.clock.Now().Unix())
	got := e.state(t, sent.ID)
	if got.State != poll.StateFailed || !strings.Contains(got.LastError, library.UnitReasonBelowProfile) || err != nil || !blocked || len(e.searched) != 1 ||
		!slices.Equal(e.client.removed, []string{"nzo-1+files"}) {
		t.Errorf("= %s %q, blocked %v (%v), searched %v, removed %v; want FAILED naming the profile, blocklisted, searched again", got.State, got.LastError, blocked, err, e.searched, e.client.removed)
	}
}

// A unit held for a person with the work it resolved to (a rule refused it) is not an import: the download waits.
func TestPoll_AUnitHeldWithItsWorkIsNotImported(t *testing.T) {
	e := newEnv(t)
	sent := e.send(t, "nzo-1")
	sessionID, unitID := e.finishImport(t, sent, false, library.UnitQueue)
	item, err := library.NewDesired(e.store).Get(t.Context(), *sent.DesiredItemID)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.sessions.SetUnitDecisions(t.Context(), sessionID, []library.UnitDecision{{UnitID: unitID, Decision: library.UnitQueue, WorkID: &item.WorkID}}); err != nil {
		t.Fatal(err)
	}
	e.run(t)
	if got := e.state(t, sent.ID); got.State != poll.StateImporting || got.LastError != poll.WaitingForReview || len(e.client.removed) != 0 {
		t.Errorf("= %s %q, removed %v; want IMPORTING waiting for review, nothing removed", got.State, got.LastError, e.client.removed)
	}
}

// A download that turns out to be another album is kept, never grabbed again, and the wanted album is searched again.
func TestPoll_ADownloadThatIsAnotherAlbumIsBlocklistedAndSearchedAgain(t *testing.T) {
	for name, test := range map[string]struct{ sameLevel, wanted, mismatch bool }{
		"another album":    {sameLevel: true, mismatch: true},
		"the wanted album": {sameLevel: true, wanted: true},
		"a type that places below the wanted work": {},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			sent := e.send(t, "nzo-1")
			sessionID, unitID := e.finishImport(t, sent, false, library.UnitCommit)
			item, err := library.NewDesired(e.store).Get(t.Context(), *sent.DesiredItemID)
			if err != nil {
				t.Fatal(err)
			}
			others, err := library.NewIdentity(e.store).ResolveWorks(t.Context(), e.clock.Now(), []library.WorkLink{{
				Provider: "musicbrainz:release-group", ExternalID: "rg-other", Confidence: 1,
				Work: library.WorkIdentity{MediaType: "music", CanonicalTitle: "Zanuvode Heka"},
			}})
			if err != nil {
				t.Fatal(err)
			}
			other := others[0]
			if test.wanted {
				other = item.WorkID
			}
			if err := e.sessions.SetUnitDecisions(t.Context(), sessionID, []library.UnitDecision{{UnitID: unitID, Decision: library.UnitCommit, WorkID: &other}}); err != nil {
				t.Fatal(err)
			}
			// An earlier failure of another kind is not an earlier mismatch.
			if _, err := e.blocklist.Create(t.Context(), library.NewBlocklistEntry{
				GUID: "guid-older", DesiredItemID: &item.ID, Reason: library.BlocklistImportFailed, Source: library.BlocklistSourceAuto, CreatedAt: 1,
			}); err != nil {
				t.Fatal(err)
			}
			job := e.jobWith(func(config *poll.Config) {
				config.Wanted = func(context.Context, int64) (int64, bool) { return item.WorkID, test.sameLevel }
				config.Title = func(context.Context, int64) string { return "Zanuvode Heka" }
			})
			if err := job.Run(t.Context(), jobs.Job{Type: poll.JobType}); err != nil {
				t.Fatalf("Run: %v", err)
			}
			note, searched := "", []int64(nil)
			if test.mismatch {
				note, searched = poll.OtherWork+": Zanuvode Heka", []int64{*sent.DesiredItemID}
			}
			told := "download.imported nzo-1 " + note
			if got := e.state(t, sent.ID); !slices.Equal(e.history, []string{told}) || !slices.Equal(e.searched, searched) {
				t.Errorf("= %s, history %q, searched %v; want %q, searched %v", got.State, e.history, e.searched, told, searched)
			}
			indexerID := int64(3)
			got, err := e.blocklist.IsBlocked(t.Context(), &indexerID, "guid-nzo-1", "", e.clock.Now().Unix())
			if err != nil || got != test.mismatch {
				t.Errorf("blocklisted = %v, %v; want %v", got, err, test.mismatch)
			}
		})
	}
}

// A download that is another work the library holds whole brings nothing: removed, blocklisted, and the wanted one searched
// again; without the item to compare with it is still turned away.
func TestPoll_ADownloadThatIsAnotherHeldWorkIsTurnedAway(t *testing.T) {
	for name, compared := range map[string]bool{"compared": true, "nothing to compare with": false} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			sent := e.send(t, "nzo-1")
			sessionID, unitID := e.finishImport(t, sent, false, library.UnitSkip)
			item, err := library.NewDesired(e.store).Get(t.Context(), *sent.DesiredItemID)
			if err != nil {
				t.Fatal(err)
			}
			others, err := library.NewIdentity(e.store).ResolveWorks(t.Context(), e.clock.Now(), []library.WorkLink{{
				Provider: "musicbrainz:release-group", ExternalID: "rg-other", Confidence: 1,
				Work: library.WorkIdentity{MediaType: "music", CanonicalTitle: "Zanuvode Heka"},
			}})
			if err != nil {
				t.Fatal(err)
			}
			if err := e.sessions.SetUnitDecisions(t.Context(), sessionID, []library.UnitDecision{
				{UnitID: unitID, Decision: library.UnitSkip, Reason: library.UnitReasonHeldElsewhere, WorkID: &others[0]},
			}); err != nil {
				t.Fatal(err)
			}
			job := e.jobWith(func(config *poll.Config) {
				config.Wanted = func(context.Context, int64) (int64, bool) { return item.WorkID, compared }
				config.Title = func(context.Context, int64) string { return "Zanuvode Heka" }
			})
			if err := job.Run(t.Context(), jobs.Job{Type: poll.JobType}); err != nil {
				t.Fatalf("Run: %v", err)
			}
			note := library.UnitReasonHeldElsewhere
			if compared {
				note += ": Zanuvode Heka"
			}
			indexerID := int64(3)
			blocked, err := e.blocklist.IsBlocked(t.Context(), &indexerID, "guid-nzo-1", "", e.clock.Now().Unix())
			got := e.state(t, sent.ID)
			if got.State != poll.StateFailed || got.LastError != note || err != nil || !blocked ||
				!slices.Equal(e.searched, []int64{*sent.DesiredItemID}) || !slices.Equal(e.client.removed, []string{"nzo-1+files"}) {
				t.Errorf("= %s %q, blocked %v (%v), searched %v, removed %v; want FAILED %q, blocklisted, searched again and removed",
					got.State, got.LastError, blocked, err, e.searched, e.client.removed, note)
			}
		})
	}
}

// Releases sharing a wrong name must not be imported one after another: from the second the item waits.
func TestPoll_ASecondMismatchWaitsInsteadOfSearchingAtOnce(t *testing.T) {
	e := newEnv(t)
	first := e.send(t, "nzo-1")
	item, err := library.NewDesired(e.store).Get(t.Context(), *first.DesiredItemID)
	if err != nil {
		t.Fatal(err)
	}
	others, err := library.NewIdentity(e.store).ResolveWorks(t.Context(), e.clock.Now(), []library.WorkLink{{
		Provider: "musicbrainz:release-group", ExternalID: "rg-other", Confidence: 1,
		Work: library.WorkIdentity{MediaType: "music", CanonicalTitle: "Zanuvode Heka"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	var postponed []string
	job := e.jobWith(func(config *poll.Config) {
		config.Wanted = func(context.Context, int64) (int64, bool) { return item.WorkID, true }
		config.Postpone = func(_ context.Context, itemID, mismatches int64) error {
			postponed = append(postponed, fmt.Sprintf("%d after %d", itemID, mismatches))
			return nil
		}
	})
	indexerID := int64(3)
	for _, ref := range []string{"nzo-1", "nzo-2"} {
		sent := first
		if ref != first.DownloadClientRef {
			sent, err = e.acquisitions.Create(t.Context(), library.NewAcquisition{
				DesiredItemID: &item.ID, IndexerID: &indexerID, CandidateGUID: "guid-" + ref, CandidateTitle: "Heka - Zanuvode",
				DownloaderID: 1, DownloadClientRef: ref, Protocol: "usenet", State: poll.StateQueued,
				CreatedAt: 1, UpdatedAt: 1, ContentHash: "nzb:content-" + ref,
			})
			if err != nil {
				t.Fatal(err)
			}
		}
		sessionID, unitID := e.finishImport(t, sent, false, library.UnitCommit)
		if err := e.sessions.SetUnitDecisions(t.Context(), sessionID, []library.UnitDecision{{UnitID: unitID, Decision: library.UnitCommit, WorkID: &others[0]}}); err != nil {
			t.Fatal(err)
		}
		if err := job.Run(t.Context(), jobs.Job{Type: poll.JobType}); err != nil {
			t.Fatalf("Run: %v", err)
		}
	}
	if want := []int64{item.ID}; !slices.Equal(e.searched, want) {
		t.Errorf("searched %v, want %v", e.searched, want)
	}
	entries, err := e.blocklist.List(t.Context(), 0, 10)
	if err != nil || len(entries) != 2 {
		t.Fatalf("blocklist = %+v, %v; want both releases", entries, err)
	}
	if want := fmt.Sprintf(`{"code":"identity_mismatch","wanted":%d,"identifiedAs":%d}`, item.WorkID, others[0]); entries[0].DetailJSON != want {
		t.Errorf("record = %s, want %s", entries[0].DetailJSON, want)
	}
	if want := []string{fmt.Sprintf("%d after 2", item.ID)}; !slices.Equal(postponed, want) {
		t.Errorf("postponed %v, want %v", postponed, want)
	}
}

// The poll runs every minute and a mass loss outlasts it: it is reported once, with what is missing, then again
// after six hours or when another set is missing.
func TestPoll_AMassLossIsReportedOnceAndNamesWhatIsMissing(t *testing.T) {
	e := newEnv(t)
	var logged bytes.Buffer
	e.logger = slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelError}))
	for _, ref := range []string{"a", "b", "c", "d"} {
		e.send(t, ref)
	}
	e.client.downloads = []download.Download{{ClientRef: "a", Name: "a", State: download.StateDownloading}}
	job := e.job()
	run := func() {
		t.Helper()
		if err := job.Run(t.Context(), jobs.Job{Type: poll.JobType}); err != nil {
			t.Fatalf("Run: %v", err)
		}
	}
	run()
	e.clock.Advance(time.Minute)
	run()
	if got := strings.Count(logged.String(), "no longer has"); got != 1 {
		t.Fatalf("reported %d times in two minutes, want once:\n%s", got, logged.String())
	}
	if !strings.Contains(logged.String(), "Home SABnzbd") || !strings.Contains(logged.String(), "missing=3") {
		t.Errorf("the report names neither the client nor how many: %s", logged.String())
	}
	e.clock.Advance(7 * time.Hour)
	run()
	if got := strings.Count(logged.String(), "no longer has"); got != 2 {
		t.Errorf("reported %d times after seven hours, want again", got)
	}
	e.client.downloads = nil
	e.clock.Advance(time.Minute)
	run()
	if got := strings.Count(logged.String(), "no longer has"); got != 3 {
		t.Errorf("reported %d times once another set is missing, want that told too", got)
	}
}

// downloading reports one running download with this much left.
func (e *env) downloading(ref string, left int64) {
	e.client.downloads = []download.Download{{ClientRef: ref, Name: "Heka-Zanuvode", State: download.StateDownloading, SizeBytes: 1 << 30, SizeLeftBytes: left}}
}

// A running download that does not move for three checks in a row is failed like one the client failed: removed with its
// files, blocklisted and searched again.
func TestPoll_AStalledDownloadIsRemovedAfterItsStrikes(t *testing.T) {
	e := newEnv(t)
	e.stall = poll.StallRules{Enabled: true, Strikes: 3, Check: 15 * time.Minute, NoProgress: 24 * time.Hour}
	sent := e.send(t, "nzo-1")
	for check := range 3 {
		e.downloading("nzo-1", 500)
		e.run(t)
		if got := e.state(t, sent.ID); got.State != poll.StateDownloading {
			t.Fatalf("check %d: %s, want still downloading", check, got.State)
		}
		e.clock.Advance(15 * time.Minute)
	}
	e.downloading("nzo-1", 500)
	e.run(t)
	got := e.state(t, sent.ID)
	if got.State != poll.StateFailed || got.LastError != "stalled: no progress for 45m0s (3 checks)" {
		t.Errorf("after three strikes: %s %q, want FAILED as stalled", got.State, got.LastError)
	}
	if !slices.Equal(e.client.removed, []string{"nzo-1+files"}) || !slices.Equal(e.searched, []int64{*sent.DesiredItemID}) {
		t.Errorf("removed %v, searched %v; want removed with files and searched again", e.client.removed, e.searched)
	}
}

// Progress between checks clears the strikes, however slow it is; checks between the interval count for nothing.
func TestPoll_ADownloadThatMovesIsNeverStalled(t *testing.T) {
	e := newEnv(t)
	e.stall = poll.StallRules{Enabled: true, Strikes: 2, Check: 15 * time.Minute, NoProgress: 24 * time.Hour}
	sent := e.send(t, "nzo-1")
	left := int64(1000)
	for range 8 {
		e.downloading("nzo-1", left)
		e.run(t)
		e.clock.Advance(5 * time.Minute)
		e.downloading("nzo-1", left)
		e.run(t)
		e.clock.Advance(10 * time.Minute)
		left -= 10
	}
	if got := e.state(t, sent.ID); got.State != poll.StateDownloading {
		t.Errorf("a slow download = %s %q, want still downloading", got.State, got.LastError)
	}
}

// A download paused for hours is not stalled: its clock starts again once it runs, and a queued one waits its turn.
func TestPoll_APausedDownloadIsNeverStruck(t *testing.T) {
	e := newEnv(t)
	e.stall = poll.StallRules{Enabled: true, Strikes: 2, Check: 15 * time.Minute, NoProgress: time.Hour}
	sent := e.send(t, "nzo-1")
	e.downloading("nzo-1", 500)
	e.run(t)
	for _, state := range []download.State{download.StatePaused, download.StateQueued} {
		e.client.downloads = []download.Download{{ClientRef: "nzo-1", Name: "Heka-Zanuvode", State: state, SizeBytes: 1 << 30, SizeLeftBytes: 500}}
		for range 6 {
			e.clock.Advance(30 * time.Minute)
			e.run(t)
		}
	}
	e.downloading("nzo-1", 500)
	e.run(t)
	e.clock.Advance(15 * time.Minute)
	e.downloading("nzo-1", 500)
	e.run(t)
	if got := e.state(t, sent.ID); got.State != poll.StateDownloading {
		t.Errorf("after six hours paused or queued and one check running: %s %q, want still downloading", got.State, got.LastError)
	}
}

// No progress for the longest wait fails a download before its strikes run out; a client without the cleanup, or a
// download above the size limit, is left alone.
func TestPoll_TheStallLimitsAndTheSwitch(t *testing.T) {
	for _, tc := range []struct {
		name   string
		rules  poll.StallRules
		failed bool
	}{
		{"an hour without progress", poll.StallRules{Enabled: true, Strikes: 50, Check: 15 * time.Minute, NoProgress: time.Hour}, true},
		{"switched off", poll.StallRules{Strikes: 1, Check: time.Minute, NoProgress: time.Minute}, false},
		{"too big to judge", poll.StallRules{Enabled: true, Strikes: 1, Check: time.Minute, NoProgress: time.Minute, IgnoreAboveBytes: 1 << 20}, false},
	} {
		e := newEnv(t)
		e.stall = tc.rules
		sent := e.send(t, "nzo-1")
		for range 5 {
			e.downloading("nzo-1", 500)
			e.run(t)
			e.clock.Advance(15 * time.Minute)
		}
		if got := e.state(t, sent.ID); (got.State == poll.StateFailed) != tc.failed {
			t.Errorf("%s: %s %q, want failed %v", tc.name, got.State, got.LastError, tc.failed)
		}
	}
}

// A stalled download's finished files are imported before it goes: only those files, from its own folder; once they
// are in the library the release is blocklisted, the download removed with what it still held, and the rest searched.
func TestPoll_AStalledDownloadBringsInWhatFinished(t *testing.T) {
	e := newEnv(t)
	e.stall = poll.StallRules{Enabled: true, Strikes: 1, Check: 15 * time.Minute, NoProgress: 24 * time.Hour}
	e.client.finishedFolder = "/downloads/complete/Heka-Zanuvode"
	e.client.finished = []string{"01 - Kelo.flac", "CD2/03 - Vosa.flac"}
	sent := e.send(t, "nzo-1")
	e.downloading("nzo-1", 500)
	e.run(t)
	e.clock.Advance(15 * time.Minute)
	e.downloading("nzo-1", 500)
	e.run(t)

	got := e.state(t, sent.ID)
	if got.State != poll.StateImporting || !strings.Contains(got.LastError, "importing the 2 finished files") {
		t.Fatalf("after the strike: %s %q, want IMPORTING its finished files", got.State, got.LastError)
	}
	if want := []string{"/downloads/complete/Heka-Zanuvode", "only: 01 - Kelo.flac, CD2/03 - Vosa.flac"}; !slices.Equal(e.imported, want) {
		t.Errorf("imported %q, want %q", e.imported, want)
	}
	if len(e.client.removed) != 0 || len(e.searched) != 0 {
		t.Fatalf("removed %v, searched %v while importing; want nothing until the import ends", e.client.removed, e.searched)
	}

	e.finishImport(t, got, true, library.UnitCommit)
	e.run(t)
	if got := e.state(t, sent.ID); got.State != poll.StateCleaned {
		t.Errorf("after the import: %s %q, want CLEANED", got.State, got.LastError)
	}
	if !slices.Equal(e.client.removed, []string{"nzo-1+files"}) || !slices.Equal(e.searched, []int64{*sent.DesiredItemID}) {
		t.Errorf("removed %v, searched %v; want the rest removed and searched for again", e.client.removed, e.searched)
	}
	indexerID := int64(3)
	if blocked, err := e.blocklist.IsBlocked(t.Context(), &indexerID, "guid-nzo-1", "", e.clock.Now().Unix()); err != nil || !blocked {
		t.Errorf("blocklisted = %v, %v; want the stalled release blocked", blocked, err)
	}
	if want := []string{"download.imported nzo-1 the finished files of a download that stalled"}; !slices.Equal(e.history, want) {
		t.Errorf("history = %q, want %q", e.history, want)
	}
}

// A finished file the import could not place keeps the stalled download in the client (Invariant 74).
func TestPoll_AStalledDownloadWithAFailedUnitIsKept(t *testing.T) {
	e := newEnv(t)
	e.stall = poll.StallRules{Enabled: true, Strikes: 1, Check: 15 * time.Minute, NoProgress: 24 * time.Hour}
	e.client.finishedFolder = "/downloads/complete/Heka-Zanuvode"
	e.client.finished = []string{"01 - Kelo.flac"}
	sent := e.send(t, "nzo-1")
	e.downloading("nzo-1", 500)
	e.run(t)
	e.clock.Advance(15 * time.Minute)
	e.downloading("nzo-1", 500)
	e.run(t)
	got := e.state(t, sent.ID)
	e.finishImport(t, got, false, library.UnitFailed)
	e.finishImport(t, got, true, library.UnitCommit)
	e.run(t)
	if got := e.state(t, sent.ID); got.State != poll.StateImported || len(e.client.removed) != 0 || len(e.searched) != 1 {
		t.Errorf("= %s, removed %v, searched %v; want IMPORTED, kept, the rest searched", got.State, e.client.removed, e.searched)
	}
}

// Finished files that brought nothing usable leave the stalled download to fail as one with nothing finished does.
func TestPoll_AStalledDownloadWhoseFinishedFilesPlaceNothingFails(t *testing.T) {
	e := newEnv(t)
	e.stall = poll.StallRules{Enabled: true, Strikes: 1, Check: 15 * time.Minute, NoProgress: 24 * time.Hour}
	e.client.finishedFolder = "/downloads/complete/Heka-Zanuvode"
	e.client.finished = []string{"01 - Kelo.flac"}
	sent := e.send(t, "nzo-1")
	e.downloading("nzo-1", 500)
	e.run(t)
	e.clock.Advance(15 * time.Minute)
	e.downloading("nzo-1", 500)
	e.run(t)
	e.finishImport(t, e.state(t, sent.ID), false, library.UnitSkip)
	e.run(t)
	if got := e.state(t, sent.ID); got.State != poll.StateFailed {
		t.Errorf("= %s %q, want FAILED", got.State, got.LastError)
	}
	if !slices.Equal(e.client.removed, []string{"nzo-1+files"}) || !slices.Equal(e.searched, []int64{*sent.DesiredItemID}) {
		t.Errorf("removed %v, searched %v; want removed and searched", e.client.removed, e.searched)
	}
}

// Finished files in a folder Solarr cannot see are not lost silently: the failure says why they stayed behind.
func TestPoll_AStalledDownloadSaysWhyItsFinishedFilesStayed(t *testing.T) {
	e := newEnv(t)
	e.stall = poll.StallRules{Enabled: true, Strikes: 1, Check: 15 * time.Minute, NoProgress: 24 * time.Hour}
	e.client.finishedFolder = "/elsewhere/incomplete/Heka-Zanuvode"
	e.client.finished = []string{"01 - Kelo.flac"}
	sent := e.send(t, "nzo-1")
	e.downloading("nzo-1", 500)
	e.run(t)
	e.clock.Advance(15 * time.Minute)
	e.downloading("nzo-1", 500)
	e.run(t)
	got := e.state(t, sent.ID)
	if got.State != poll.StateFailed || !strings.Contains(got.LastError, "its finished files were not imported: /elsewhere/incomplete/Heka-Zanuvode is outside every download folder") {
		t.Errorf("= %s %q, want FAILED saying why the finished files stayed", got.State, got.LastError)
	}
}

func TestPoll_RecordsHowLongARunningDownloadTook(t *testing.T) {
	e := newEnv(t)
	e.send(t, "nzo-1")
	e.client.downloads = []download.Download{{ClientRef: "nzo-1", Name: "Heka-Zanuvode", State: download.StateDownloading, SizeBytes: 4_000}}
	e.run(t)
	e.clock.Advance(40 * time.Second)
	e.client.downloads = []download.Download{{ClientRef: "nzo-1", Name: "Heka-Zanuvode", State: download.StateCompleted, SizeBytes: 4_000,
		Path: "/downloads/complete/Heka-Zanuvode"}}
	e.run(t)
	if !slices.Equal(e.speeds, []string{"1:4000:40"}) {
		t.Errorf("speeds = %v, want one download of 4000 bytes in 40 seconds on client 1", e.speeds)
	}
}

func TestPoll_ADownloadFirstSeenFinishedMeasuresNothing(t *testing.T) {
	e := newEnv(t)
	e.send(t, "nzo-1")
	e.clock.Advance(time.Hour)
	e.client.downloads = []download.Download{{ClientRef: "nzo-1", Name: "Heka-Zanuvode", State: download.StateCompleted, SizeBytes: 4_000,
		Path: "/downloads/complete/Heka-Zanuvode"}}
	e.run(t)
	if len(e.speeds) != 0 {
		t.Errorf("speeds = %v, want none: the download was never seen running", e.speeds)
	}
}

// A job a person deleted in the client is theirs to have deleted: recorded, not blocklisted, not searched again.
func TestPoll_ADownloadTheClientDroppedIsNotBlocklistedOrSearchedAgain(t *testing.T) {
	e := newEnv(t)
	sent := e.send(t, "nzo-1")
	e.client.downloads = []download.Download{{ClientRef: "nzo-1", Name: "nzo-1", State: download.StateRemoved, Error: "NZBGet reports DELETED/MANUAL"}}
	e.run(t)
	if got := e.state(t, sent.ID); got.State != poll.StateFailed || got.LastError != "NZBGet reports DELETED/MANUAL" {
		t.Errorf("= %s %q, want FAILED with the client's reason", got.State, got.LastError)
	}
	indexerID := int64(3)
	if blocked, err := e.blocklist.IsBlocked(t.Context(), &indexerID, "guid-nzo-1", "", e.clock.Now().Unix()); err != nil || blocked {
		t.Errorf("blocklisted = %v, %v; want the release left alone", blocked, err)
	}
	if len(e.searched) != 0 {
		t.Errorf("searched %v, want no new search", e.searched)
	}
}

// cancellingClient has a person cancel the download in the middle of a pass, after the pass read its rows.
type cancellingClient struct {
	*fakeClient
	cancel func()
}

func (c *cancellingClient) Downloads(ctx context.Context, category string) ([]download.Download, error) {
	c.cancel()
	return c.fakeClient.Downloads(ctx, category)
}

func TestPoll_ADownloadCancelledDuringThePassIsNotWrittenBack(t *testing.T) {
	e := newEnv(t)
	sent := e.send(t, "nzo-1")
	e.client.downloads = []download.Download{{ClientRef: "nzo-1", Name: "nzo-1", State: download.StateDownloading}}
	e.driver = &cancellingClient{fakeClient: e.client, cancel: func() {
		if err := e.acquisitions.SetState(t.Context(), sent.ID, poll.StateCancelled, "removed from the queue", e.clock.Now().Unix()); err != nil {
			t.Error(err)
		}
	}}
	e.run(t)
	if got := e.state(t, sent.ID); got.State != poll.StateCancelled {
		t.Errorf("= %s, want CANCELLED: the pass must not resurrect what a person removed", got.State)
	}
}

// A client that answers by reference is asked for these downloads alone, so a finished one cannot fall out of a window.
type referencingClient struct {
	*fakeClient
	asked [][]string
}

func (r *referencingClient) DownloadsByRef(_ context.Context, refs []string) ([]download.Download, error) {
	r.asked = append(r.asked, refs)
	return r.downloads, nil
}

func TestPoll_AsksAClientThatCanForTheDownloadsItTracks(t *testing.T) {
	e := newEnv(t)
	sent := e.send(t, "nzo-1")
	tracking := &referencingClient{fakeClient: e.client}
	e.client.downloads = []download.Download{{ClientRef: "nzo-1", Name: "nzo-1", State: download.StateDownloading}}
	e.driver = tracking
	e.run(t)
	if len(tracking.asked) != 1 || !slices.Equal(tracking.asked[0], []string{"nzo-1"}) {
		t.Errorf("asked %v, want exactly the tracked reference", tracking.asked)
	}
	if got := e.state(t, sent.ID); got.State != poll.StateDownloading {
		t.Errorf("= %s, want DOWNLOADING", got.State)
	}
}

// The Queue screen reads a shared client for the downloads Solarr sent, not for everything the client holds.
func TestQueue_AsksAClientThatCanForTheDownloadsItTracks(t *testing.T) {
	e := newEnv(t)
	e.send(t, "nzo-1")
	tracking := &referencingClient{fakeClient: e.client}
	e.client.downloads = []download.Download{{ClientRef: "nzo-1", Name: "Heka-Zanuvode", State: download.StateDownloading}}
	job := poll.NewJob(poll.Config{
		Acquisitions: e.acquisitions, Clock: e.clock,
		Clients: func(context.Context) (map[int64]poll.Client, error) {
			return map[int64]poll.Client{1: {Name: "SABnzbd", Client: tracking}}, nil
		},
	})
	if _, _, err := job.Queue(t.Context()); err != nil {
		t.Fatalf("Queue: %v", err)
	}
	if len(tracking.asked) != 1 || !slices.Equal(tracking.asked[0], []string{"nzo-1"}) {
		t.Errorf("asked %v, want exactly the tracked reference", tracking.asked)
	}
}

// A client that cannot use its own disk says nothing about the release: it waits in the queue, not blocklisted or searched again.
func TestPoll_ALocalClientErrorKeepsTheDownloadWaiting(t *testing.T) {
	e := newEnv(t)
	sent := e.send(t, "nzo-1")
	e.client.downloads = []download.Download{{ClientRef: "nzo-1", Name: "x", State: download.StateFailed, Error: "disk full", LocalError: true}}
	e.run(t)
	first := e.state(t, sent.ID)
	e.clock.Advance(time.Minute)
	e.run(t)
	if again := e.state(t, sent.ID); again.UpdatedAt != first.UpdatedAt {
		t.Errorf("updated at %d then %d; want the same waiting message not written again", first.UpdatedAt, again.UpdatedAt)
	}

	if got := e.state(t, sent.ID); got.State != poll.StateDownloading || got.LastError != "disk full" || len(e.searched) != 0 {
		t.Errorf("= %s %q, searched %d; want DOWNLOADING with the client's message and no search", got.State, got.LastError, len(e.searched))
	}
	indexerID := int64(3)
	if blocked, err := e.blocklist.IsBlocked(t.Context(), &indexerID, "guid-nzo-1", "", e.clock.Now().Unix()); err != nil || blocked {
		t.Errorf("blocklisted = %v, %v; want the release left alone", blocked, err)
	}

	e.client.downloads = []download.Download{{ClientRef: "nzo-1", Name: "x", State: download.StateDownloading, SizeBytes: 10, SizeLeftBytes: 5}}
	e.run(t)
	if got := e.state(t, sent.ID); got.State != poll.StateDownloading || got.LastError != "" {
		t.Errorf("after the client recovers = %s %q, want DOWNLOADING with no message", got.State, got.LastError)
	}
}

// What fails after a sign-out is asked for again once, from the same peer, and only a refusal fails the release.
func TestPoll_AFailureAfterASignOutIsAskedForAgain(t *testing.T) {
	offline := download.Download{ClientRef: "nzo-1", Name: "x", State: download.StateFailed, Error: download.OfflineError, LocalError: true}
	failed := download.Download{ClientRef: "nzo-1", Name: "x", State: download.StateFailed, Error: "Completed, Errored"}
	for name, tc := range map[string]struct {
		answer  error
		state   string
		message string
		retries int
	}{
		"the peer takes it":           {nil, poll.StateDownloading, "", 1},
		"the client is not reachable": {errors.New("timeout"), poll.StateDownloading, download.OfflineError, 1},
		"the peer refuses":            {download.ErrRefused, poll.StateFailed, "Completed, Errored", 1},
	} {
		e := newEnv(t)
		sent := e.send(t, "nzo-1")
		e.client.retryErr = tc.answer
		e.client.downloads = []download.Download{offline}
		e.run(t)
		e.client.downloads = []download.Download{failed}
		_ = e.job().Run(t.Context(), jobs.Job{Type: poll.JobType}) // the unreachable client is the run's error
		got := e.state(t, sent.ID)
		if got.State != tc.state || got.LastError != tc.message || len(e.client.retried) != tc.retries {
			t.Errorf("%s: %s %q, retried %v", name, got.State, got.LastError, e.client.retried)
		}
	}
}

func TestPoll_ASignOutLeavesNoMessageAndNoStallClock(t *testing.T) {
	e := newEnv(t)
	sent := e.send(t, "nzo-1")
	if err := e.acquisitions.SetStall(t.Context(), sent.ID, library.StallState{LeftBytes: 5, ProgressAt: 1, CheckedAt: 1}); err != nil {
		t.Fatal(err)
	}
	e.client.downloads = []download.Download{{ClientRef: "nzo-1", Name: "x", State: download.StateFailed, Error: download.OfflineError, LocalError: true}}
	e.run(t)
	if _, found, err := e.acquisitions.Stall(t.Context(), sent.ID); err != nil || found {
		t.Errorf("stall clock kept: %v %v", found, err)
	}
	e.client.downloads = []download.Download{{ClientRef: "nzo-1", Name: "x", State: download.StateQueued}}
	e.run(t)
	if got := e.state(t, sent.ID); got.State != poll.StateDownloading || got.LastError != "" || len(e.client.retried) != 0 {
		t.Errorf("= %s %q, retried %v", got.State, got.LastError, e.client.retried)
	}
}

// A client whose folder is shared between downloads names the files this one brought, and only those are imported.
func TestPoll_ADownloadInASharedFolderImportsOnlyItsOwnFiles(t *testing.T) {
	e := newEnv(t)
	sent := e.send(t, "nzo-1")
	e.client.own = []string{"01.flac", "02.flac"}
	e.client.downloads = []download.Download{{ClientRef: "nzo-1", Name: "Heka-Zanuvode", State: download.StateCompleted, Path: "/downloads/complete/Heka-Zanuvode"}}
	e.run(t)

	if got := e.state(t, sent.ID); got.State != poll.StateImporting {
		t.Fatalf("= %s, want IMPORTING", got.State)
	}
	if want := []string{"/downloads/complete/Heka-Zanuvode", "only: 01.flac, 02.flac"}; !slices.Equal(e.imported, want) {
		t.Errorf("imported %v, want %v", e.imported, want)
	}
}

func TestPoll_ADownloadLaidDownAsSeveralFoldersIsGatheredBeforeTheImport(t *testing.T) {
	e := newEnv(t)
	sent := e.send(t, "nzo-1")
	for _, folder := range []string{"/downloads/CD1", "/downloads/CD2"} {
		if err := e.fsys.MkdirAll(folder, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	e.client.gatherTarget, e.client.gatherSources = "/downloads/.solarr/d-1", []string{"/downloads/CD1", "/downloads/CD2"}
	e.client.downloads = []download.Download{{ClientRef: "nzo-1", Name: "Zanuvode", State: download.StateCompleted, Path: "/downloads/.solarr/d-1"}}
	e.run(t)
	e.run(t) // a second poll finds the folders already moved and does not fail

	if got := e.state(t, sent.ID); got.State != poll.StateImporting {
		t.Fatalf("= %s, want IMPORTING", got.State)
	}
	for _, moved := range []string{"/downloads/.solarr/d-1/CD1", "/downloads/.solarr/d-1/CD2"} {
		if _, err := e.fsys.Stat(moved); err != nil {
			t.Errorf("%s: %v, want the disc folder gathered", moved, err)
		}
	}
	if _, err := e.fsys.Stat("/downloads/CD1"); err == nil {
		t.Error("/downloads/CD1 is still where slskd left it")
	}
	if want := []string{"/downloads/.solarr/d-1"}; !slices.Equal(e.imported, want) {
		t.Errorf("imported %v, want %v", e.imported, want)
	}
}

// A finished download the client no longer lists, whose files are still there, waits for a person rather than failing.
func TestPoll_AVanishedDownloadWithItsFilesStillThereWaits(t *testing.T) {
	for _, stillThere := range []bool{true, false} {
		e := newEnv(t)
		sent := e.send(t, "nzo-1")
		e.client.downloads = []download.Download{{ClientRef: "nzo-1", Name: "x", State: download.StateCompleted, Path: "/downloads/complete/Later"}}
		e.run(t)
		if got := e.state(t, sent.ID); got.State != poll.StateCompleted {
			t.Fatalf("unreadable folder: %s, want COMPLETED", got.State)
		}
		if stillThere {
			if err := e.fsys.MkdirAll("/downloads/complete/Later", 0o755); err != nil {
				t.Fatal(err)
			}
		}
		e.client.downloads = nil
		e.run(t)
		e.clock.Advance(11 * time.Minute)
		e.run(t)
		e.run(t)
		got := e.state(t, sent.ID)
		if stillThere && (got.State != poll.StateCompleted || !strings.Contains(got.LastError, "still in /downloads/complete/Later") || len(e.imported) != 0 || len(e.history) != 0) {
			t.Errorf("files there: %s %q, imported %v, history %v; want it waiting with the folder named", got.State, got.LastError, e.imported, e.history)
		}
		if !stillThere && got.State != poll.StateFailed {
			t.Errorf("files gone: %s, want FAILED", got.State)
		}
	}
}

func TestPoll_NothingIsAskedForAgainWhileNothingMayBeSent(t *testing.T) {
	e := newEnv(t)
	sent := e.send(t, "nzo-1")
	held := e.jobWith(func(config *poll.Config) { config.MayRetry = func() bool { return false } })
	for _, entry := range []download.Download{
		{ClientRef: "nzo-1", Name: "x", State: download.StateFailed, Error: download.OfflineError, LocalError: true},
		{ClientRef: "nzo-1", Name: "x", State: download.StateFailed, Error: "Completed, Errored"},
	} {
		e.client.downloads = []download.Download{entry}
		if err := held.Run(t.Context(), jobs.Job{Type: poll.JobType}); err != nil {
			t.Fatal(err)
		}
	}
	if got := e.state(t, sent.ID); got.State == poll.StateFailed || got.LastError != download.OfflineError || len(e.client.retried) != 0 {
		t.Errorf("%s %q, retried %v; want it left waiting", got.State, got.LastError, e.client.retried)
	}
}
