package app

import (
	"testing"

	"github.com/makearr/Solarr/internal/acquiring/dispatch"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/service/coldstorage"
)

// A title that left the hot set is fetched and searched by nothing on its own, is not missing, and its leaving is no
// removal the other side could follow. A change of its metadata alters none of that.
func TestColdLeft(t *testing.T) {
	ctx := t.Context()
	opened := openSyncLibrary(t)
	syncExec(t, opened, `INSERT INTO work (id, media_type, canonical_title, sort_title, added_at, updated_at) VALUES (1, 'movie', 'Film', 'film', 1, 1)`)
	syncExec(t, opened, `INSERT INTO desired_item (id, work_id, category_id, profile_id, state, monitored) VALUES (1, 1, 7, 1, 'COMPLETE', 1)`)
	p := &process{library: opened}
	cold := library.NewCold(opened)
	unit := coldstorage.ColdUnit{WorkID: 1, ItemID: 1, Monitored: true}
	// What a removal records before the file goes, then what recycling leaves behind.
	if err := p.coldMonitor(ctx, unit, false); err != nil {
		t.Fatal(err)
	}
	if err := cold.Leave(ctx, []library.ColdPart{{ItemID: 1, Size: 10, AddedAt: 1, WasMonitored: true}}, 2); err != nil {
		t.Fatal(err)
	}
	syncExec(t, opened, `UPDATE desired_item SET state = 'MISSING' WHERE id = 1`)
	// The title changes, as a sync would bring it.
	syncExec(t, opened, `UPDATE work SET canonical_title = 'Film, renamed', updated_at = 9 WHERE id = 1`)

	for _, origin := range []dispatch.GrabOrigin{dispatch.GrabAutomatic, dispatch.GrabRSS} {
		if away, _, err := (peerHunt{p: p}).stored(ctx, 1, origin, nil); err != nil || !away {
			t.Errorf("%v: left to the peer = %t, %v", origin, away, err)
		}
	}
	if away, _, err := (peerHunt{p: p}).stored(ctx, 1, dispatch.GrabUser, nil); err != nil || away {
		t.Errorf("a person's search is held back: %t, %v", away, err)
	}
	var wanted int
	if err := opened.Read().QueryRowContext(ctx, `SELECT COUNT(*) FROM desired_item WHERE monitored = 1 AND state IN ('MISSING', 'PARTIAL')`).Scan(&wanted); err != nil || wanted != 0 {
		t.Errorf("wanted = %d, %v", wanted, err)
	}
	removals, err := library.NewPeers(opened).Removals(ctx, 7, 0)
	if err != nil || len(removals) != 0 {
		t.Errorf("removals for the other side = %v, %v", removals, err)
	}
}

// The cold queries run against the real schema.
func TestColdWork(t *testing.T) {
	ctx := t.Context()
	opened := openSyncLibrary(t)
	syncExec(t, opened, `INSERT INTO work (id, media_type, canonical_title, sort_title, added_at, updated_at) VALUES (1, 'tv', 'Show', 'show', 1, 1)`)
	syncExec(t, opened, `INSERT INTO work_part (id, work_id, media_ref, sort_key) VALUES (1, 1, 's01e01', '001'), (2, 1, 's01e02', '002')`)
	syncExec(t, opened, `INSERT INTO desired_item (id, work_id, category_id, profile_id, state, satisfaction_kind, media_ref) VALUES (1, 1, 7, 1, 'PARTIAL', 'SET', 's01')`)
	syncExec(t, opened, `INSERT INTO media_object (id, size_bytes, quick_hash, first_seen_at) VALUES (1, 10, 'q', 1)`)
	syncExec(t, opened, `INSERT INTO library_path (media_object_id, root_folder_id, rel_path, link_kind, is_primary, created_at) VALUES (1, 3, 'a.mkv', 'copy', 1, 1)`)
	syncExec(t, opened, `INSERT INTO desired_item_file (desired_item_id, media_object_id, media_ref, added_at) VALUES (1, 1, 's01e01', 5)`)
	syncExec(t, opened, `INSERT INTO playback_state (server_id, server_user_id, work_id, part_id, played, position_ms, last_played_at, updated_at) VALUES (1, 'u', 1, 1, 0, 100, 50, 50)`)
	cold := library.NewCold(opened)
	if err := cold.SetPinned(ctx, 1, true); err != nil {
		t.Fatal(err)
	}
	works, err := cold.Works(ctx, 7, 0, 10)
	if err != nil || len(works) != 1 {
		t.Fatalf("works = %v, %v", works, err)
	}
	work, err := cold.Work(ctx, 7, 1)
	if err != nil || len(work.Files) != 1 || len(work.Watch) != 1 || !work.Watch[0].Started || len(work.Pieces) != 2 || !work.Pinned {
		t.Errorf("work = %+v, %v", work, err)
	}
	if converting, err := cold.Converting(ctx, 1); err != nil || converting {
		t.Errorf("converting = %t, %v", converting, err)
	}
}
