package library_test

import (
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
)

func TestPeersHeldAndWaiting(t *testing.T) {
	opened, _ := newLibrary(t)
	for _, statement := range []string{
		`INSERT INTO work (id, media_type, canonical_title, sort_title, added_at, updated_at) VALUES (1, 'tv', 'Example', 'example', 1, 1), (2, 'movie', 'Another', 'another', 1, 1)`,
		`INSERT INTO work_external_id (provider, external_id, work_id, first_seen_at) VALUES ('tmdb', '10', 1, 1), ('tmdb', '11', 2, 1)`,
		`INSERT INTO desired_item (id, work_id, category_id, profile_id, state) VALUES (1, 1, 7, 1, 'PARTIAL'), (2, 2, 7, 1, 'MISSING')`,
		`INSERT INTO media_object (id, size_bytes, quick_hash, kind, first_seen_at) VALUES (5, 10, 'aa', 'video', 1), (6, 11, 'bb', 'video', 1)`,
		`INSERT INTO library_path (media_object_id, root_folder_id, rel_path, link_kind, is_primary, created_at) VALUES (5, 1, 'a.mkv', 'copy', 1, 1)`,
		`INSERT INTO desired_item_file (desired_item_id, media_object_id, role, media_ref, added_at) VALUES (1, 5, 'primary', 's01e01', 1), (1, 5, 'primary', 's01e02', 1), (1, 6, 'primary', 's01e03', 1)`,
	} {
		execute(t, opened, statement)
	}
	peers := library.NewPeers(opened)

	item, found, err := peers.PeerItem(t.Context(), 1)
	want := library.PeerItem{MediaType: "tv", ExternalIDs: map[string]string{"tmdb": "10"}, CategoryID: 7}
	if err != nil || !found || !reflect.DeepEqual(item, want) {
		t.Fatalf("item %+v %v %v", item, found, err)
	}
	if _, found, err := peers.PeerItem(t.Context(), 9); err != nil || found {
		t.Fatalf("a gone item: %v %v", found, err)
	}
	// The movie with the same id is another thing; a file with no path on disk is not held.
	held, err := peers.Held(t.Context(), item, []int64{7})
	wantHeld := library.Held{ItemIDs: []int64{1}, Files: []library.PeerFile{{MediaObjectID: 5, FileKey: library.FileKey{SizeBytes: 10, QuickHash: "aa"}, RootFolderID: 1, RelPath: "a.mkv", Parts: []string{"s01e01", "s01e02"}, AddedAt: 1}}}
	if err != nil || !reflect.DeepEqual(held, wantHeld) {
		t.Fatalf("held %+v, %v", held, err)
	}
	other := item
	other.MediaType = "movie"
	if held, err := peers.Held(t.Context(), other, []int64{7}); err != nil || len(held.ItemIDs) != 0 {
		t.Fatalf("another media type's: %+v, %v", held, err)
	}
	if held, err := peers.Held(t.Context(), item, []int64{8}); err != nil || len(held.ItemIDs) != 0 || len(held.Files) != 0 {
		t.Fatalf("another library's: %+v, %v", held, err)
	}

	own, err := peers.ItemFiles(t.Context(), 1)
	if err != nil || !reflect.DeepEqual(own, wantHeld.Files) {
		t.Fatalf("own files %+v, %v", own, err)
	}
	wanted := []library.PeerFile{{MediaObjectID: 9, FileKey: library.FileKey{SizeBytes: 12, QuickHash: "cc"}, RootFolderID: 4, RelPath: "d/e.mkv"}}
	for range 2 {
		if err := peers.Want(t.Context(), 1, 3, wanted, 50); err != nil {
			t.Fatal(err)
		}
	}
	fetches, err := peers.Fetches(t.Context(), 1)
	wantFetch := library.PeerFetch{ItemID: 1, PeerID: 3, PeerMediaObjectID: 9, PeerRootID: 4, RelPath: "d/e.mkv", FileKey: wanted[0].FileKey, State: library.PeerFetchWanted, CreatedAt: 50}
	if err != nil || len(fetches) != 1 {
		t.Fatalf("fetches %+v, %v", fetches, err)
	}
	wantFetch.ID = fetches[0].ID
	if fetches[0] != wantFetch {
		t.Fatalf("fetch %+v, want %+v", fetches[0], wantFetch)
	}
	if err := peers.SetFetch(t.Context(), wantFetch.ID, library.PeerFetchImporting, true, "cut", 60); err != nil {
		t.Fatal(err)
	}
	if items, err := peers.ImportingItems(t.Context(), 0, 10); err != nil || !reflect.DeepEqual(items, []int64{1}) {
		t.Fatalf("importing %v, %v", items, err)
	}

	for at, since := range []int64{100, 200} {
		if err := peers.Wait(t.Context(), 1, 3, library.PeerAcquiring, since); err != nil {
			t.Fatal(at, err)
		}
	}
	peer, reason, since, waiting, err := peers.Waiting(t.Context(), 1)
	if err != nil || !waiting || peer != 3 || reason != library.PeerAcquiring || since != 100 {
		t.Fatalf("waiting %d %s %d %v %v", peer, reason, since, waiting, err)
	}
	if err := peers.Forget(t.Context(), 3); err != nil {
		t.Fatal(err)
	}
	if _, _, _, waiting, _ := peers.Waiting(t.Context(), 1); waiting {
		t.Error("a forgotten peer is still waited for")
	}
	if fetches, err := peers.Fetches(t.Context(), 1); err != nil || len(fetches) != 0 {
		t.Errorf("a forgotten peer's open fetches stay: %+v, %v", fetches, err)
	}
	if err := peers.Resume(t.Context(), 1); err != nil {
		t.Fatal(err)
	}
}
