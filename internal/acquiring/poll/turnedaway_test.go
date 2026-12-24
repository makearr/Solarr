package poll_test

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/acquiring/download"
	"github.com/makearr/Solarr/internal/acquiring/poll"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/jobs"
)

const refusedFile = jobDir + "/one.mkv"

// refused is a finished download whose only unit the import skipped for reason.
func refused(t *testing.T, e *env, reason string) library.Acquisition {
	t.Helper()
	e.client.leaves = true
	sent := e.send(t, "nzo-1")
	if _, err := e.store.WriteDB().ExecContext(t.Context(), "UPDATE acquisition SET candidate_title = ? WHERE id = ?", "Heka Zanuvode GRP", sent.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.acquisitions.SetPath(t.Context(), sent.ID, jobDir, 2); err != nil {
		t.Fatal(err)
	}
	e.write(t, refusedFile, "picture")
	e.write(t, jobDir+"/a.nfo", "x")
	sessionID, unitID := e.finishImport(t, sent, false, library.UnitSkip)
	if err := e.sessions.SetUnitDecisions(t.Context(), sessionID, []library.UnitDecision{{UnitID: unitID, Decision: library.UnitSkip, Reason: reason}}); err != nil {
		t.Fatal(err)
	}
	return sent
}

func TestPoll_ATurnedAwayDownloadIsTidied(t *testing.T) {
	for _, reason := range []string{library.UnitReasonDuplicate, library.UnitReasonBelowProfile, library.UnitReasonWorse, "BLOCKED_PATTERN: matched", "BLOCKED_CONTENT: a hash"} {
		t.Run(reason, func(t *testing.T) {
			e := newEnv(t)
			sent := refused(t, e, reason)
			e.run(t)

			if got := e.state(t, sent.ID); got.State != poll.StateFailed {
				t.Errorf("state %s, want FAILED", got.State)
			}
			if e.exists(jobDir) || len(e.recycled) != 2 {
				t.Errorf("folder there %t, recycled %v", e.exists(jobDir), e.recycled)
			}
		})
	}
}

func TestPoll_AFileThatWaitsOrIsUnknownKeepsTheFolder(t *testing.T) {
	for name, reason := range map[string]string{"skipped by a person": "skipped by you", "no library": library.UnitReasonNoLibraryFits} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			refused(t, e, reason)
			e.run(t)

			if !e.exists(refusedFile) || len(e.recycled) != 0 {
				t.Errorf("file there %t, recycled %v", e.exists(refusedFile), e.recycled)
			}
		})
	}
}

func TestPoll_ATurnedAwayTorrentSharesBeforeItGoes(t *testing.T) {
	e := newEnv(t)
	e.removeDone, e.seedRatio = true, 2
	sent := refused(t, e, library.UnitReasonBelowProfile)
	e.client.leaves = false
	e.run(t)

	if got := e.state(t, sent.ID); got.State != poll.StateFailed || len(e.client.removed) != 0 {
		t.Fatalf("state %s, removed %v: want FAILED and still in the client", got.State, e.client.removed)
	}
	if held, err := e.acquisitions.ListSeeding(t.Context()); err != nil || len(held) != 1 {
		t.Fatalf("seeding %v %v", held, err)
	}

	e.client.downloads = []download.Download{{ClientRef: "nzo-1", Name: "Heka-Zanuvode", State: download.StateCompleted, Ratio: 3}}
	e.run(t)
	held, err := e.acquisitions.ListSeeding(t.Context())
	if got := e.state(t, sent.ID); err != nil || len(held) != 0 || len(e.client.removed) != 1 || got.State != poll.StateFailed {
		t.Errorf("seeding %v %v, removed %v, state %s", held, err, e.client.removed, got.State)
	}
}

func TestPoll_ATorrentWithBlockedContentIsNotShared(t *testing.T) {
	e := newEnv(t)
	e.removeDone, e.seedRatio = true, 2
	refused(t, e, "BLOCKED_PATTERN: matched")
	e.client.leaves = false
	e.run(t)

	if len(e.client.removed) != 1 {
		t.Errorf("removed %v", e.client.removed)
	}
}

func TestPoll_OneFileNotTurnedAwayKeepsTheFolder(t *testing.T) {
	for name, other := range map[string]library.UnitDecision{
		"waiting":           {Decision: library.UnitQueue},
		"held duplicate":    {Decision: library.UnitQueue, Reason: library.UnitReasonDuplicate},
		"failed":            {Decision: library.UnitFailed},
		"skipped by hand":   {Decision: library.UnitSkip, Reason: "skipped by you"},
		"no library for it": {Decision: library.UnitSkip, Reason: library.UnitReasonNoLibraryFits},
		"too small for it":  {Decision: library.UnitSkip, Reason: library.UnitReasonTooSmall},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			sent := refused(t, e, library.UnitReasonDuplicate)
			sessions, err := e.sessions.ListForAcquisition(t.Context(), sent.ID)
			if err != nil {
				t.Fatal(err)
			}
			units, err := e.sessions.AddUnits(t.Context(), sessions[0].ID, []library.NewUnit{{RelPath: "other", Shape: library.UnitSet, FileCount: 1, EvidenceJSON: "{}"}})
			if err != nil {
				t.Fatal(err)
			}
			other.UnitID = units[0]
			if err := e.sessions.SetUnitDecisions(t.Context(), sessions[0].ID, []library.UnitDecision{other}); err != nil {
				t.Fatal(err)
			}
			e.run(t)

			if !e.exists(refusedFile) || len(e.recycled) != 0 {
				t.Errorf("file there %t, recycled %v", e.exists(refusedFile), e.recycled)
			}
		})
	}
}

// A download that failed an audio gate is blocklisted and searched again at once, and its files stay for the person
// the unit waits for.
func TestPoll_AReleaseThatFailsAnAudioGateIsBlocklistedAndItsFilesStay(t *testing.T) {
	e := newEnv(t)
	sent := e.send(t, "nzo-1")
	sessionID, unitID := e.finishImport(t, sent, false, library.UnitQueue)
	reason := library.UnitReasonAudioGate + ": cut short (01.flac: decodes 0:29 of 4:12)"
	if err := e.sessions.SetUnitDecisions(t.Context(), sessionID, []library.UnitDecision{{UnitID: unitID, Decision: library.UnitQueue, Reason: reason}}); err != nil {
		t.Fatal(err)
	}
	e.run(t)
	e.run(t)
	indexerID := int64(3)
	blocked, err := e.blocklist.IsBlocked(t.Context(), &indexerID, "guid-nzo-1", "", e.clock.Now().Unix())
	got := e.state(t, sent.ID)
	if got.State != poll.StateFailed || err != nil || !blocked || len(e.searched) != 1 || len(e.client.removed) != 0 {
		t.Errorf("= %s %q, blocked %v (%v), searched %v, removed %v; want FAILED, blocklisted, searched once, data kept", got.State, got.LastError, blocked, err, e.searched, e.client.removed)
	}
}

// An item whose every release is broken, or a check that is wrong, must not be downloaded one after another.
func TestPoll_FromTheSecondFailedAudioGateTheItemWaits(t *testing.T) {
	e := newEnv(t)
	first := e.send(t, "nzo-1")
	var postponed []string
	job := e.jobWith(func(config *poll.Config) {
		config.Postpone = func(_ context.Context, itemID, failures int64) error {
			postponed = append(postponed, fmt.Sprintf("%d after %d", itemID, failures))
			return nil
		}
	})
	indexerID := int64(3)
	reason := library.UnitReasonAudioGate + ": damaged (01.flac)"
	for _, ref := range []string{"nzo-1", "nzo-2", "nzo-3"} {
		sent := first
		if ref != first.DownloadClientRef {
			var err error
			sent, err = e.acquisitions.Create(t.Context(), library.NewAcquisition{
				DesiredItemID: first.DesiredItemID, IndexerID: &indexerID, CandidateGUID: "guid-" + ref, CandidateTitle: "Heka - Zanuvode",
				DownloaderID: 1, DownloadClientRef: ref, Protocol: "usenet", State: poll.StateQueued,
				CreatedAt: 1, UpdatedAt: 1, ContentHash: "nzb:content-" + ref,
			})
			if err != nil {
				t.Fatal(err)
			}
		}
		sessionID, unitID := e.finishImport(t, sent, false, library.UnitQueue)
		if err := e.sessions.SetUnitDecisions(t.Context(), sessionID, []library.UnitDecision{{UnitID: unitID, Decision: library.UnitQueue, Reason: reason}}); err != nil {
			t.Fatal(err)
		}
		if err := job.Run(t.Context(), jobs.Job{Type: poll.JobType}); err != nil {
			t.Fatalf("Run: %v", err)
		}
	}
	item := *first.DesiredItemID
	if want := []int64{item}; !slices.Equal(e.searched, want) {
		t.Errorf("searched %v, want %v", e.searched, want)
	}
	if want := []string{fmt.Sprintf("%d after 2", item), fmt.Sprintf("%d after 3", item)}; !slices.Equal(postponed, want) {
		t.Errorf("postponed %v, want %v", postponed, want)
	}
	entries, err := e.blocklist.List(t.Context(), 0, 10)
	if err != nil || len(entries) != 3 || entries[0].DetailJSON != `{"code":"audio_gate"}` {
		t.Errorf("blocklist = %+v, %v; want the three releases, each recorded as held by the audio check", entries, err)
	}
}
