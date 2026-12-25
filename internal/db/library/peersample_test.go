package library_test

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
)

func TestPeersSampleWorksAndHolding(t *testing.T) {
	opened, _ := newLibrary(t)
	for id := 1; id <= 4; id++ {
		execute(t, opened, fmt.Sprintf(`INSERT INTO work (id, media_type, canonical_title, sort_title, added_at, updated_at) VALUES (%d, 'movie', 'Example %d', 'example', 1, 1)`, id, id))
		execute(t, opened, fmt.Sprintf(`INSERT INTO work_external_id (provider, external_id, work_id, first_seen_at) VALUES ('tmdb', '%d0', %d, 1)`, id, id))
		category := 7
		if id == 4 {
			category = 8
		}
		execute(t, opened, fmt.Sprintf(`INSERT INTO desired_item (work_id, category_id, profile_id, state) VALUES (%d, %d, 1, 'MISSING')`, id, category))
	}
	peers := library.NewPeers(opened)

	count, err := peers.WorkCount(t.Context(), 7)
	if err != nil || count != 3 {
		t.Fatalf("count %d, %v", count, err)
	}
	sample, err := peers.SampleWorks(t.Context(), 7, 2)
	if want := []map[string]string{{"tmdb": "10"}, {"tmdb": "20"}}; err != nil || !reflect.DeepEqual(sample, want) {
		t.Fatalf("sample %v, %v", sample, err)
	}
	holding, err := peers.LibrariesHolding(t.Context(), []map[string]string{{"tmdb": "20"}, {"tmdb": "40"}, {"tmdb": "99"}})
	if want := [][]int64{{7}, {8}, nil}; err != nil || !reflect.DeepEqual(holding, want) {
		t.Fatalf("holding %v, %v", holding, err)
	}
}

// Copies of the same bytes add up to one fact, and a root that is not the caller's tells nothing.
func TestPeersFileFacts(t *testing.T) {
	opened, _ := newLibrary(t)
	for id, root := range map[int]int{1: 1, 2: 1, 3: 2} {
		execute(t, opened, fmt.Sprintf(`INSERT INTO media_object (id, size_bytes, quick_hash, kind, first_seen_at) VALUES (%d, 10, 'aa', 'video', 1)`, id))
		execute(t, opened, fmt.Sprintf(`INSERT INTO library_path (media_object_id, root_folder_id, rel_path, link_kind, created_at) VALUES (%d, %d, 'f%d.mkv', 'copy', 1)`, id, root, id))
	}
	execute(t, opened, `INSERT INTO media_object_stash_phash (media_object_id, size_bytes, phash, attempted_at) VALUES (1, 10, -1, 1)`)
	execute(t, opened, `INSERT INTO video_preview (media_object_id, algorithm_version, has_frame, has_sheet, made_at) VALUES (2, 3, 1, 0, 1)`)
	execute(t, opened, `INSERT INTO media_object_fingerprint (media_object_id, audio_fp) VALUES (3, x'01020304')`)
	peers := library.NewPeers(opened)
	key := library.FileKey{SizeBytes: 10, QuickHash: "aa"}

	keys, err := peers.FileKeys(t.Context(), []int64{1, 9})
	if want := map[int64]library.FileKey{1: key}; err != nil || !reflect.DeepEqual(keys, want) {
		t.Fatalf("keys %v, %v", keys, err)
	}
	phash := ^uint64(0)
	facts, err := peers.FileFacts(t.Context(), []library.FileKey{key}, []int64{1})
	want := []library.FileFact{{FileKey: key, MediaObjectID: 2, StashPhash: &phash, PreviewVersion: 3, HasFrame: true}}
	if err != nil || !reflect.DeepEqual(facts, want) {
		t.Fatalf("facts %+v, %v", facts, err)
	}
	for name, ask := range map[string][]library.FileKey{"another size": {{SizeBytes: 11, QuickHash: "aa"}}, "another hash": {{SizeBytes: 10, QuickHash: "bb"}}} {
		if facts, err := peers.FileFacts(t.Context(), ask, []int64{1}); err != nil || len(facts) != 0 {
			t.Errorf("%s: %+v, %v", name, facts, err)
		}
	}
	if facts, err := peers.FileFacts(t.Context(), []library.FileKey{key}, nil); err != nil || len(facts) != 0 {
		t.Errorf("no root: %+v, %v", facts, err)
	}
}
