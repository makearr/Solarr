package poll_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/acquiring/download"
	"github.com/makearr/Solarr/internal/acquiring/poll"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/jobs"
)

func (e *env) runQuietly(t *testing.T) {
	t.Helper()
	_ = e.job().Run(t.Context(), jobs.Job{Type: poll.JobType})
}

func finished(ref string) download.Download {
	return download.Download{ClientRef: ref, Name: "Heka-Zanuvode", State: download.StateCompleted}
}

func TestPoll_AnImportedDownloadTheClientWouldNotRemoveIsRemovedLater(t *testing.T) {
	e := newEnv(t)
	sent := e.send(t, "nzo-1")
	e.finishImport(t, sent, true, library.UnitCommit)
	e.client.downloads = []download.Download{finished("nzo-1")}
	e.client.removeErr = errors.New("connection refused")
	e.runQuietly(t)
	if got := e.state(t, sent.ID); got.State != poll.StateImported || !strings.Contains(got.LastError, "could not be removed") {
		t.Fatalf("= %s %q, want IMPORTED with the removal pending", got.State, got.LastError)
	}
	e.client.removeErr = nil
	e.run(t)
	if got := e.state(t, sent.ID); got.State != poll.StateCleaned || got.LastError != "" || len(e.client.removed) != 1 {
		t.Errorf("= %s %q, removed %v; want CLEANED once the client answers", got.State, got.LastError, e.client.removed)
	}
}

func TestPoll_AFailedDownloadTheClientWouldNotRemoveIsRemovedLater(t *testing.T) {
	e := newEnv(t)
	e.removeDone = false // a failed download goes whatever happens to finished ones
	sent := e.send(t, "nzo-1")
	e.client.downloads = []download.Download{{ClientRef: "nzo-1", Name: "x", State: download.StateFailed, Error: "bad articles"}}
	e.client.removeErr = errors.New("connection refused")
	e.run(t)
	if got := e.state(t, sent.ID); got.State != poll.StateFailed || !strings.HasPrefix(got.LastError, "bad articles; could not be removed") {
		t.Fatalf("= %s %q, want FAILED with the removal pending", got.State, got.LastError)
	}
	e.client.removeErr = nil
	e.run(t)
	held, err := e.acquisitions.ListSeeding(t.Context())
	if got := e.state(t, sent.ID); got.State != poll.StateFailed || got.LastError != "bad articles" ||
		len(e.client.removed) != 1 || len(held) != 0 || err != nil {
		t.Errorf("= %s %q, removed %v, still followed %v %v", got.State, got.LastError, e.client.removed, held, err)
	}
}

// A torrent sent again is the same entry in the client: what the earlier download is done with, the later one needs.
func TestPoll_ATorrentInUseAgainIsNotRemovedForTheEarlierDownload(t *testing.T) {
	e := newEnv(t)
	e.seedRatio = 1
	earlier := e.send(t, "hash")
	e.finishImport(t, earlier, true, library.UnitCommit)
	seeded := finished("hash")
	e.client.downloads = []download.Download{seeded}
	e.run(t)
	if got := e.state(t, earlier.ID); got.State != poll.StateImported {
		t.Fatalf("earlier = %s, want IMPORTED and seeding", got.State)
	}
	later := e.send(t, "hash")
	seeded.State, seeded.Ratio = download.StateDownloading, 5
	e.client.downloads = []download.Download{seeded}
	e.run(t)
	if len(e.client.removed) != 0 {
		t.Fatalf("removed %v while download %d uses it", e.client.removed, later.ID)
	}
	e.clock.Advance(11 * time.Minute)
	e.run(t)
	if got := e.state(t, earlier.ID); got.State != poll.StateCleaned || len(e.client.removed) != 0 {
		t.Errorf("earlier = %s, removed %v; want it over and the torrent left to the later one", got.State, e.client.removed)
	}
}

func TestPoll_ATimeGoalIsCountedHereWhenTheClientDoesNotSay(t *testing.T) {
	e := newEnv(t)
	e.seedMinutes = 60
	sent := e.send(t, "hash")
	e.finishImport(t, sent, true, library.UnitCommit)
	silent := finished("hash")
	silent.NoSeedingTime = true
	e.client.downloads = []download.Download{silent}
	e.run(t)
	e.clock.Advance(59 * time.Minute)
	e.run(t)
	if len(e.client.removed) != 0 {
		t.Fatalf("removed %v before the hour", e.client.removed)
	}
	e.clock.Advance(time.Minute)
	e.run(t)
	if got := e.state(t, sent.ID); got.State != poll.StateCleaned {
		t.Errorf("= %s after the hour, want CLEANED", got.State)
	}
}

func TestPoll_NothingIsGatheredOutsideTheDownloadFolders(t *testing.T) {
	e := newEnv(t)
	sent := e.send(t, "nzo-1")
	for _, folder := range []string{"/music/CD1", "/downloads/CD2"} {
		if err := e.fsys.MkdirAll(folder, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	e.client.gatherTarget, e.client.gatherSources = "/downloads/.solarr/d-1", []string{"/music/CD1", "/downloads/CD2"}
	entry := finished("nzo-1")
	entry.Path = "/downloads/.solarr/d-1"
	e.client.downloads = []download.Download{entry}
	e.run(t)
	if !e.exists("/music/CD1") || !e.exists("/downloads/.solarr/d-1/CD2") {
		t.Error("want the folder outside left alone and the other gathered")
	}

	other := e.send(t, "nzo-2")
	e.client.gatherTarget = "/music/new"
	outside := finished("nzo-2")
	outside.Path = "/music/new"
	e.client.downloads = append(e.client.downloads, outside)
	e.run(t)
	if e.exists("/music/new") {
		t.Error("made a folder outside the download folders")
	}
	if got := e.state(t, other.ID); got.State != poll.StateCompleted || !strings.Contains(got.LastError, "outside every download folder") {
		t.Errorf("= %s %q, want COMPLETED saying why (first is %d)", got.State, got.LastError, sent.ID)
	}
}

// The poll runs every minute; a download that waits is not written again each time.
func TestPoll_AWaitingDownloadIsNotWrittenEveryMinute(t *testing.T) {
	e := newEnv(t)
	sent := e.send(t, "nzo-1")
	e.finishImport(t, sent, false, library.UnitQueue)
	e.client.downloads = []download.Download{finished("nzo-1")}
	e.run(t)
	before := e.state(t, sent.ID)
	e.clock.Advance(time.Minute)
	e.run(t)
	if after := e.state(t, sent.ID); before.LastError != poll.WaitingForReview || after.UpdatedAt != before.UpdatedAt {
		t.Errorf("note %q, written at %d and again at %d", before.LastError, before.UpdatedAt, after.UpdatedAt)
	}
}

func TestPoll_AStalledDownloadTheClientWouldNotRemoveIsRemovedLater(t *testing.T) {
	e := newEnv(t)
	e.stall = poll.StallRules{Enabled: true, Strikes: 1, Check: 15 * time.Minute, NoProgress: 24 * time.Hour}
	e.client.finishedFolder, e.client.finished = "/downloads/complete/Heka-Zanuvode", []string{"01 - Kelo.flac"}
	sent := e.send(t, "nzo-1")
	e.downloading("nzo-1", 500)
	e.run(t)
	e.clock.Advance(15 * time.Minute)
	e.run(t)
	e.finishImport(t, e.state(t, sent.ID), true, library.UnitCommit)
	e.client.removeErr = errors.New("connection refused")
	e.run(t)
	if got := e.state(t, sent.ID); got.State != poll.StateImported {
		t.Fatalf("= %s, want IMPORTED while the client refuses", got.State)
	}
	e.client.removeErr = nil
	e.run(t)
	if got := e.state(t, sent.ID); got.State != poll.StateCleaned || len(e.client.removed) != 1 {
		t.Errorf("= %s, removed %v; want CLEANED once the client answers", got.State, e.client.removed)
	}
}
