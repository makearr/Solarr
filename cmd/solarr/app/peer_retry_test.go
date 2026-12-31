package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/jobs"
)

func TestPeerRetryWait(t *testing.T) {
	for attempts, want := range map[int64]time.Duration{1: 5 * time.Minute, 3: 5 * time.Minute, 4: 20 * time.Minute, 5: 80 * time.Minute, 9: 24 * time.Hour, 500: 24 * time.Hour} {
		if got := peerRetryWait(attempts); got != want {
			t.Errorf("after %d tries %v, want %v", attempts, got, want)
		}
	}
}

// A broken transfer is due when its wait is over, a refused file when another version runs; a person's try is at once.
func TestPeerFetch_FailedOnesComeBack(t *testing.T) {
	ctx := context.Background()
	opened := openSyncLibrary(t)
	peers := library.NewPeers(opened)
	syncExec(t, opened, `INSERT INTO work (id, media_type, canonical_title, sort_title, added_at, updated_at) VALUES (1, 'tv', 'Invented', 'invented', 1, 1)`)
	syncExec(t, opened, `INSERT INTO desired_item (id, work_id, category_id, profile_id, state, monitored, satisfaction_kind, required_count) VALUES (1, 1, 7, 1, 'MISSING', 1, 'SET', 3)`)
	files := func(hashes ...string) []library.PeerFile {
		out := make([]library.PeerFile, len(hashes))
		for at, hash := range hashes {
			out[at] = library.PeerFile{MediaObjectID: int64(at + 1), FileKey: library.FileKey{SizeBytes: 10, QuickHash: hash}, RelPath: hash + ".mkv"}
		}
		return out
	}
	if err := peers.Want(ctx, 1, 4, files("a", "b", "c"), 100); err != nil {
		t.Fatal(err)
	}
	all, err := peers.Fetches(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := peers.Fail(ctx, all[0].ID, true, "cut", library.FailHold{RetryAt: 500}, 200); err != nil {
		t.Fatal(err)
	}
	if err := peers.Fail(ctx, all[1].ID, false, "too short", library.FailHold{RefusedBy: "one"}, 200); err != nil {
		t.Fatal(err)
	}
	due := func(now int64, version string) string {
		t.Helper()
		found, err := peers.DueFetches(ctx, 0, now, version, 10)
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprint(found)
	}
	for _, one := range []struct {
		now           int64
		version, want string
	}{
		{499, "one", "[]"},
		{500, "one", fmt.Sprintf("[{%d 1}]", all[0].ID)},
		{499, "two", fmt.Sprintf("[{%d 1}]", all[1].ID)},
	} {
		if got := due(one.now, one.version); got != one.want {
			t.Errorf("at %d under %s: %s, want %s", one.now, one.version, got, one.want)
		}
	}
	// Not while the item's files are importing: both would share the staging folder.
	if err := peers.SetFetch(ctx, all[2].ID, library.PeerFetchImporting, false, "", 200); err != nil {
		t.Fatal(err)
	}
	if got := due(1000, "two"); got != "[]" {
		t.Errorf("due while importing: %s", got)
	}
	if err := peers.SetFetch(ctx, all[2].ID, library.PeerFetchDone, false, "", 200); err != nil {
		t.Fatal(err)
	}
	// A failed file leaves the item to be asked about again, for what else the other side has.
	syncExec(t, opened, `INSERT INTO peer_work (peer_id, peer_work_id, work_id, synced_at) VALUES (4, 1, 1, 1)`)
	if asked, err := peers.ItemsToAskAgain(ctx, 4, 7, 0, 10); err != nil || len(asked) != 1 {
		t.Errorf("asked again: %v %v", asked, err)
	}
	// Another file there replaces the refused one here; the same one stays refused.
	if err := peers.Want(ctx, 1, 4, []library.PeerFile{{MediaObjectID: 2, FileKey: library.FileKey{SizeBytes: 10, QuickHash: "b"}}, {MediaObjectID: 1, FileKey: library.FileKey{SizeBytes: 11, QuickHash: "a2"}, RelPath: "a.mkv"}}, 300); err != nil {
		t.Fatal(err)
	}
	after, err := peers.Fetches(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	var states []string
	for _, fetch := range after {
		states = append(states, fetch.QuickHash+" "+string(fetch.State))
	}
	if got, want := fmt.Sprint(states), "[b failed c done a2 wanted]"; got != want {
		t.Errorf("fetches %s, want %s", got, want)
	}
}

// A file that breaks is given up at once when others arrived, which go on to the import; alone it gets the job's tries.
// The sweep and a person both want it again.
func TestPeerFetch_ABrokenFileHoldsNothingBack(t *testing.T) {
	ctx := context.Background()
	server := newGoldenServer(t)
	p := server.process
	libraries := server.seedLibraries(t)
	var item, category int64
	if err := p.library.Read().QueryRowContext(ctx, "SELECT id, category_id FROM desired_item WHERE work_id = ?", libraries.album).Scan(&item, &category); err != nil {
		t.Fatal(err)
	}
	syncExec(t, p.library, `UPDATE desired_item SET state = 'MISSING' WHERE id = ?`, item)
	dir := t.TempDir()
	root, err := p.cache.CreateRootFolder(ctx, dir, "spare")
	if err != nil {
		t.Fatal(err)
	}
	for _, attached := range p.cache.Snapshot().RootFoldersForCategory(category) {
		if err := p.cache.DetachRootFolder(ctx, category, attached.ID); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.cache.AttachRootFolder(ctx, settings.CategoryRoot{CategoryID: category, RootFolderID: root.ID, Weight: 1, AcceptsNew: true}); err != nil {
		t.Fatal(err)
	}
	peers := library.NewPeers(p.library)
	// The second names no file at all, which is a failure that needs no paired instance to happen.
	if err := peers.Want(ctx, item, 4, []library.PeerFile{
		{MediaObjectID: 1, FileKey: library.FileKey{SizeBytes: 1, QuickHash: "a"}, RelPath: "Album/01.flac"},
		{MediaObjectID: 2, FileKey: library.FileKey{SizeBytes: 1, QuickHash: "b"}, RelPath: ".."},
	}, 100); err != nil {
		t.Fatal(err)
	}
	run := func() error {
		payload, _ := json.Marshal(peerFetchPayload{ItemID: item})
		return peerFetchJob{p}.Run(ctx, jobs.Job{Type: peerFetchJobType, Payload: payload})
	}
	states := func() (out []string) {
		t.Helper()
		rows, err := p.library.Read().QueryContext(ctx, `SELECT state || ' ' || attempts || ' ' || (retry_at > 0) FROM peer_fetch ORDER BY id`)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var one string
			if err := rows.Scan(&one); err != nil {
				t.Fatal(err)
			}
			out = append(out, one)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}
	expect := func(what string, want ...string) {
		t.Helper()
		if got := states(); !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", what, got, want)
		}
	}
	// Alone, with nothing arrived: the job itself tries again.
	syncExec(t, p.library, `UPDATE peer_fetch SET state = 'done' WHERE rel_path = 'Album/01.flac'`)
	if err := run(); err == nil {
		t.Error("the job did not ask to be tried again")
	}
	expect("alone", "done 0 0", "wanted 1 0")
	syncExec(t, p.library, `UPDATE peer_fetch SET state = 'wanted', attempts = 0`)
	staged := filepath.Join(peerStaging(root, item), "Album", "01.flac")
	if err := os.MkdirAll(filepath.Dir(staged), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(staged, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := run(); err != nil {
		t.Fatal(err)
	}
	expect("beside an arrived file", "importing 0 0", "failed 1 1")
	// Its time comes, but not while the other is importing.
	syncExec(t, p.library, `UPDATE peer_fetch SET retry_at = 1 WHERE state = 'failed'`)
	if err := p.retryPeerFetches(ctx); err != nil {
		t.Fatal(err)
	}
	expect("while importing", "importing 0 0", "failed 1 1")
	syncExec(t, p.library, `UPDATE peer_fetch SET state = 'done' WHERE state = 'importing'`)
	if err := p.retryPeerFetches(ctx); err != nil {
		t.Fatal(err)
	}
	expect("by the sweep", "done 0 0", "wanted 1 0")
	syncExec(t, p.library, `UPDATE peer_fetch SET state = 'failed', attempts = 3, retry_at = ? WHERE state = 'wanted'`, int64(1)<<40)
	var id int64
	if err := p.library.Read().QueryRowContext(ctx, `SELECT id FROM peer_fetch WHERE state = 'failed'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if count, err := p.retryTransfers(ctx, id+1); err != nil || count != 0 {
		t.Errorf("another one: %d %v", count, err)
	}
	if count, err := p.retryTransfers(ctx, id); err != nil || count != 1 {
		t.Errorf("asked for: %d %v", count, err)
	}
	expect("by a person", "done 0 0", "wanted 0 0")

	// An import that broke down judged nothing: the file waits and comes again, under this version too.
	syncExec(t, p.library, `UPDATE peer_fetch SET state = 'importing', created_at = 0 WHERE state = 'wanted'`)
	sessions := library.NewImportSessions(p.library)
	session, err := sessions.Create(ctx, library.NewSession{SourcePath: peerStaging(root, item), Origin: library.ImportOriginPeer, StartedAt: 5})
	if err != nil {
		t.Fatal(err)
	}
	if err := sessions.Finish(ctx, session, library.ImportFailed, 6, "the disk is full"); err != nil {
		t.Fatal(err)
	}
	if err := p.finishPeerFetches(ctx); err != nil {
		t.Fatal(err)
	}
	expect("after an import that broke", "done 0 0", "failed 1 1")
}
