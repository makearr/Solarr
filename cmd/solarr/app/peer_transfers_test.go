package app

import (
	"testing"

	"github.com/makearr/Solarr/internal/acquiring/download"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/statistics"
)

// A file on its way has no download client: it is listed on its own, and history names the instance.
func TestPeerFetch_ListedAndRecorded(t *testing.T) {
	server := newGoldenServer(t)
	server.seedLibraries(t)
	p, ctx := server.process, t.Context()
	item := wantedItems(t, server, "music")[0]
	peers := library.NewPeers(p.library)
	file := library.PeerFile{MediaObjectID: 5, RootFolderID: 1, RelPath: "Album/01.flac", FileKey: library.FileKey{SizeBytes: 100, QuickHash: "h"}}
	if err := peers.Want(ctx, item, 9, []library.PeerFile{file}, 1); err != nil {
		t.Fatal(err)
	}
	listed, err := p.peerTransfers(ctx)
	if err != nil || len(listed) != 1 {
		t.Fatalf("%+v %v", listed, err)
	}
	if got := listed[0]; got.File != "01.flac" || got.SizeBytes != 100 || got.ReceivedBytes != 0 || got.Importing || got.Title == "" || got.WorkID == 0 {
		t.Errorf("transfer %+v", got)
	}
	fetches, err := peers.Fetches(ctx, item)
	if err != nil || len(fetches) != 1 {
		t.Fatalf("%+v %v", fetches, err)
	}
	p.recordPeerFetch(ctx, fetches[0], download.HistoryImported)
	rows, err := statistics.NewHistory(p.statistics).List(ctx, 0, 1<<62, 10)
	if err != nil || len(rows) != 1 {
		t.Fatalf("%+v %v", rows, err)
	}
	if got := rows[0]; got.ReleaseTitle != "01.flac" || got.Detail != "from a paired instance" || got.WorkID != listed[0].WorkID || got.CategoryID == 0 {
		t.Errorf("history %+v", got)
	}
}

// A file the import holds back is given up with the import's reason; one a changed peer offers later is a new fetch.
func TestPeerFetch_ARefusedFileEndsAsFailed(t *testing.T) {
	server := newGoldenServer(t)
	server.seedLibraries(t)
	p, ctx := server.process, t.Context()
	item := wantedItems(t, server, "music")[0]
	peers := library.NewPeers(p.library)
	files := []library.PeerFile{
		{MediaObjectID: 5, RootFolderID: 1, RelPath: "Music/Album/01.flac", FileKey: library.FileKey{SizeBytes: 100, QuickHash: "a"}},
		{MediaObjectID: 6, RootFolderID: 1, RelPath: "Music/Album/02.flac", FileKey: library.FileKey{SizeBytes: 200, QuickHash: "b"}},
	}
	if err := peers.Want(ctx, item, 9, files, 10); err != nil {
		t.Fatal(err)
	}
	fetches, err := peers.Fetches(ctx, item)
	if err != nil || len(fetches) != 2 {
		t.Fatalf("%+v %v", fetches, err)
	}
	for _, fetch := range fetches {
		if err := peers.SetFetch(ctx, fetch.ID, library.PeerFetchImporting, false, "", 10); err != nil {
			t.Fatal(err)
		}
	}
	desired, err := library.NewDesired(p.library).Get(ctx, item)
	if err != nil {
		t.Fatal(err)
	}
	root, found := p.stagingRoot(desired.CategoryID)
	if !found {
		t.Fatal("no staging root")
	}
	sessions := library.NewImportSessions(p.library)
	finished := func(started int64, units []library.NewUnit, decide func(at int) string) int64 {
		id, err := sessions.Create(ctx, library.NewSession{SourcePath: peerStaging(root, item), Origin: library.ImportOriginPeer, StartedAt: started})
		if err != nil {
			t.Fatal(err)
		}
		ids, err := sessions.AddUnits(ctx, id, units)
		if err != nil {
			t.Fatal(err)
		}
		for at, unit := range ids {
			decision := library.UnitDecision{UnitID: unit, Decision: decide(at), Reason: "length does not fit"}
			if decision.Decision == library.UnitCommit {
				decision.WorkID, decision.Reason = &desired.WorkID, ""
			}
			if err := sessions.SetUnitDecisions(ctx, id, []library.UnitDecision{decision}); err != nil {
				t.Fatal(err)
			}
		}
		if err := sessions.Finish(ctx, id, library.ImportDone, started+1, ""); err != nil {
			t.Fatal(err)
		}
		return id
	}
	// An earlier try's session of the same folder says nothing about these files.
	finished(1, []library.NewUnit{{RelPath: "Music/Album/02.flac", Shape: "FILE"}}, func(int) string { return library.UnitQueue })
	if err := p.finishPeerFetches(ctx); err != nil {
		t.Fatal(err)
	}
	if left, err := peers.Fetches(ctx, item); err != nil || left[0].State != library.PeerFetchImporting {
		t.Fatalf("settled by an earlier try: %+v %v", left, err)
	}
	held := finished(20, []library.NewUnit{{RelPath: "Music/Album/01.flac", Shape: "FILE"}, {RelPath: "Music/Album/02.flac", Shape: "FILE"}},
		func(at int) string { return []string{library.UnitQueue, library.UnitCommit}[at] })
	if err := p.finishPeerFetches(ctx); err != nil {
		t.Fatal(err)
	}
	after, err := peers.Fetches(ctx, item)
	if err != nil {
		t.Fatal(err)
	}
	// Only the file held back is given up; the one placed is done.
	if after[0].State != library.PeerFetchFailed || after[0].LastError != "length does not fit" || after[1].State != library.PeerFetchDone || after[1].LastError != "" {
		t.Errorf("fetches %+v", after)
	}
	// A refusal waits for another version or file, not for time.
	if due, err := peers.DueFetches(ctx, 0, 1<<40, p.build.Version, 10); err != nil || len(due) != 0 {
		t.Errorf("due under the version that refused: %+v %v", due, err)
	}
	if due, err := peers.DueFetches(ctx, 0, 0, "another", 10); err != nil || len(due) != 1 {
		t.Errorf("due under another version: %+v %v", due, err)
	}
	units, err := sessions.ListUnits(ctx, held)
	if err != nil || len(units) != 2 || units[0].Decision != library.UnitSkip || units[1].Decision != library.UnitCommit {
		t.Errorf("still on the review list: %+v %v", units, err)
	}
	listed, err := p.peerTransfers(ctx)
	if err != nil || len(listed) != 1 || !listed[0].Failed || listed[0].Problem != "length does not fit" {
		t.Errorf("listed %+v %v", listed, err)
	}
}
