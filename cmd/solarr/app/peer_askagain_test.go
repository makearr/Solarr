package app

import (
	"context"
	"database/sql"
	"log/slog"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/platform/instancelink"
	"github.com/makearr/Solarr/internal/service/federation"
)

func syncExec(t *testing.T, opened *store.Store, statement string, args ...any) {
	t.Helper()
	if err := opened.Write(t.Context(), store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, statement, args...)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// The peer may only now have a file: what lacks one is asked about again, though nothing changed there.
func TestPeerSync_AsksAgainForWhatIsLacking(t *testing.T) {
	ctx := t.Context()
	opened := openSyncLibrary(t)
	peers := library.NewPeers(opened)
	for id, state := range map[int64]string{1: "MISSING", 2: "COMPLETE", 3: "PARTIAL", 4: "MISSING", 5: "MISSING", 6: "MISSING"} {
		syncExec(t, opened, `INSERT INTO work (id, media_type, canonical_title, sort_title, added_at, updated_at) VALUES (?, 'movie', 'Film', 'film', 1, 1)`, id)
		syncExec(t, opened, `INSERT INTO desired_item (id, work_id, category_id, profile_id, state) VALUES (?, ?, 7, 1, ?)`, id, id, state)
		// 6 was never synced with this peer.
		if id != 6 {
			syncExec(t, opened, `INSERT INTO peer_work (peer_id, peer_work_id, work_id, their_seq, synced_at) VALUES (3, ?, ?, 1, 1)`, id*10, id)
		}
	}
	syncExec(t, opened, `UPDATE peer_work SET declined_at = 1 WHERE work_id = 4`)
	file := []library.PeerFile{{MediaObjectID: 8, RootFolderID: 1, RelPath: "a.mkv", FileKey: library.FileKey{SizeBytes: 9, QuickHash: "h"}}}
	if err := peers.Want(ctx, 5, 3, file, 1); err != nil {
		t.Fatal(err)
	}

	var asked [][]int64
	has := false
	pass := peerSync{
		store: peers, remote: &otherSide{}, mediaType: "movie", logger: slog.New(slog.DiscardHandler),
		link: settings.PeerLibrary{PeerID: 3, CategoryID: 7, PeerCategoryID: 8, Files: settings.PeerFilesAll},
		took: func(ctx context.Context, items []int64) {
			asked = append(asked, items)
			if !has {
				return
			}
			for _, item := range items {
				if err := peers.Want(ctx, item, 3, file, 2); err != nil {
					t.Fatal(err)
				}
			}
		},
	}
	// The peer has nothing at first, the file at the second pass; then nothing is left to ask.
	for _, has = range []bool{false, true, true} {
		if _, err := pass.run(ctx, 0, func(int64) error { return nil }); err != nil {
			t.Fatal(err)
		}
		if next, err := pass.askAgain(ctx, 0); err != nil || next != 0 {
			t.Fatal(next, err)
		}
	}
	// Item 1 and 3 are still wanted, so asked again: the job that was to bring them may have given up.
	if !reflect.DeepEqual(asked, [][]int64{{1, 3, 5}, {1, 3, 5}, {1, 3, 5}}) {
		t.Errorf("asked %v", asked)
	}
	syncExec(t, opened, `UPDATE peer_fetch SET state = 'done' WHERE desired_item_id = 1`)
	syncExec(t, opened, `UPDATE peer_fetch SET state = 'importing' WHERE desired_item_id = 3`)
	syncExec(t, opened, `UPDATE peer_fetch SET state = 'failed' WHERE desired_item_id = 5`)
	if items, err := peers.ItemsToAskAgain(ctx, 3, 7, 0, 9); err != nil || !reflect.DeepEqual(items, []int64{1, 5}) {
		t.Errorf("one waiting for the import is asked again, or a failed one is not: %v %v", items, err)
	}
	if items, err := peers.ItemsToAskAgain(ctx, 3, 7, 0, 1); err != nil || !reflect.DeepEqual(items, []int64{1}) {
		t.Errorf("a fetched one still lacking is asked again: %v %v", items, err)
	}
	if items, err := peers.ItemsToAskAgain(ctx, 3, 7, 1, 1); err != nil || !reflect.DeepEqual(items, []int64{5}) {
		t.Errorf("after the place %v %v", items, err)
	}
}

// A full copy fills the linked library with what another library holds; any other pair does not want it twice.
func TestPeerSync_HeldInAnotherLibrary(t *testing.T) {
	for files, wantAdded := range map[settings.PeerFiles]int{settings.PeerFilesAll: 1, settings.PeerFilesWanted: 0, settings.PeerFilesNone: 0} {
		t.Run(string(files), func(t *testing.T) {
			opened := openSyncLibrary(t)
			syncExec(t, opened, `INSERT INTO work (id, media_type, canonical_title, sort_title, added_at, updated_at) VALUES (1, 'movie', 'Film', 'film', 1, 1)`)
			syncExec(t, opened, `INSERT INTO work_external_id (provider, external_id, work_id, first_seen_at) VALUES ('tmdb:movie', '10', 1, 1)`)
			syncExec(t, opened, `INSERT INTO desired_item (work_id, category_id, profile_id, state) VALUES (1, 9, 1, 'MISSING')`)
			// An earlier pass of another pair saw it.
			syncExec(t, opened, `INSERT INTO peer_work (peer_id, peer_work_id, work_id, their_seq, declined_at, synced_at) VALUES (3, 1, 1, 1, 1, 1)`)
			added := 0
			pass := peerSync{
				store: library.NewPeers(opened), mediaType: "movie", workKind: "movie", logger: slog.New(slog.DiscardHandler),
				remote: &otherSide{works: []instancelink.Work{{ID: 1, MediaType: "movie", ExternalIDs: map[string]string{"tmdb:movie": "10"}}}},
				link:   settings.PeerLibrary{PeerID: 3, CategoryID: 7, PeerCategoryID: 8, Files: files},
				addIDs: map[string][]media.AddID{"movie": {{Source: "tmdb", Key: "tmdb:movie"}}},
				add: func(context.Context, string, string, string, bool) (int64, error) {
					added++
					return 1, nil
				},
			}
			counts, err := pass.run(t.Context(), 0, func(int64) error { return nil })
			if err != nil || added != wantAdded || counts.Declined != 0 || counts.Added+counts.Updated != 1 {
				t.Errorf("added %d, %+v %v", added, counts, err)
			}
		})
	}
}

// A new library has no folder yet: nothing is queued that could not be staged, and it is found once the folder is there.
func TestPeerHunt_WaitsForAFolder(t *testing.T) {
	server := newGoldenServer(t)
	server.seedLibraries(t)
	p, ctx := server.process, t.Context()
	item := wantedItems(t, server, "music")[0]
	wanted, err := library.NewDesired(p.library).Get(ctx, item)
	if err != nil {
		t.Fatal(err)
	}
	roots := p.cache.Snapshot().RootFoldersForCategory(wanted.CategoryID)
	for _, root := range roots {
		if err := p.cache.DetachRootFolder(ctx, wanted.CategoryID, root.ID); err != nil {
			t.Fatal(err)
		}
	}
	answers := []federation.PeerHaving{{PeerID: 9, Having: instancelink.Having{Files: []instancelink.HeldFile{
		{MediaObjectID: 5, RootFolderID: 1, RelPath: "Album/01.flac", FileKey: instancelink.FileKey{Size: 100, QuickHash: "h"}, Parts: []string{"1-1"}},
	}}}}
	hunt := peerHunt{p: p}
	if _, fetching, err := hunt.fetch(ctx, item, answers); err != nil || fetching {
		t.Fatal(fetching, err)
	}
	if fetches, err := library.NewPeers(p.library).Fetches(ctx, item); err != nil || len(fetches) != 0 {
		t.Fatal("queued without a folder", fetches, err)
	}
	if err := p.cache.AttachRootFolder(ctx, settings.CategoryRoot{CategoryID: wanted.CategoryID, RootFolderID: roots[0].ID, Weight: 1, AcceptsNew: true}); err != nil {
		t.Fatal(err)
	}
	if _, fetching, err := hunt.fetch(ctx, item, answers); err != nil || !fetching {
		t.Fatal(fetching, err)
	}
}
