package library_test

import (
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
)

func TestPeerCompare(t *testing.T) {
	opened, _ := newLibrary(t)
	for _, statement := range []string{
		`INSERT INTO work (id, media_type, canonical_title, sort_title, added_at, updated_at) VALUES (1, 'movie', 'Alpha', 'alpha', 1, 1), (2, 'movie', 'Bravo', 'bravo', 1, 1), (3, 'movie', 'Cedar', 'cedar', 1, 1), (4, 'movie', 'Delta', 'delta', 1, 1)`,
		`INSERT INTO desired_item (id, work_id, category_id, profile_id, state) VALUES (1, 1, 7, 1, 'COMPLETE'), (2, 2, 7, 1, 'MISSING'), (3, 3, 7, 1, 'COMPLETE'), (4, 4, 7, 1, 'MISSING')`,
		`INSERT INTO media_object (id, size_bytes, quick_hash, first_seen_at) VALUES (1, 1, 'a', 1), (3, 3, 'c', 1)`,
		`INSERT INTO library_path (media_object_id, root_folder_id, rel_path, link_kind, is_primary, created_at) VALUES (1, 1, 'a.mkv', 'hardlink', 1, 1), (3, 1, 'c.mkv', 'hardlink', 1, 1)`,
		`INSERT INTO desired_item_file (desired_item_id, media_object_id, role, added_at) VALUES (1, 1, 'primary', 1), (3, 3, 'primary', 1)`,
	} {
		execute(t, opened, statement)
	}
	peers := library.NewPeers(opened)
	for peerWork, link := range map[int64]library.PeerWorkLink{20: {WorkID: 2, TheirFiles: 1}, 30: {WorkID: 3, TheirFiles: 2}, 40: {WorkID: 4}} {
		if err := peers.SetPeerWork(t.Context(), 9, peerWork, link, 1); err != nil {
			t.Fatal(err)
		}
	}
	alpha := library.Compared{WorkID: 1, Title: "Alpha", SortTitle: "alpha", Here: true}
	bravo := library.Compared{WorkID: 2, Title: "Bravo", SortTitle: "bravo", There: true}
	cedar := library.Compared{WorkID: 3, Title: "Cedar", SortTitle: "cedar", Here: true, There: true}
	for side, want := range map[library.PeerSide][]library.Compared{
		library.PeerSideAll: {alpha, bravo, cedar}, library.PeerSideHere: {alpha}, library.PeerSideThere: {bravo}, library.PeerSideBoth: {cedar},
	} {
		got, err := peers.PeerCompare(t.Context(), 9, 7, side, "", 0, 10)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %+v %v", side, got, err)
		}
	}
	if got, err := peers.PeerCompare(t.Context(), 9, 7, library.PeerSideAll, "alpha", 1, 1); err != nil || !reflect.DeepEqual(got, []library.Compared{bravo}) {
		t.Errorf("after alpha: %+v %v", got, err)
	}
}
