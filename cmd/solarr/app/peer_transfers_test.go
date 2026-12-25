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
