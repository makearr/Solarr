package app

import (
	"context"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/acquiring/dispatch"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/instancelink"
	"github.com/makearr/Solarr/internal/service/coldstorage"
	"github.com/makearr/Solarr/internal/service/federation"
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

// A film's last part leaving takes the film's own flag with it, and coming back restores both.
func TestColdMonitorSwitchesAnItemWithItsLastPart(t *testing.T) {
	ctx := t.Context()
	opened := openSyncLibrary(t)
	syncExec(t, opened, `INSERT INTO work (id, media_type, canonical_title, sort_title, added_at, updated_at) VALUES (1, 'movie', 'Film', 'film', 1, 1)`)
	syncExec(t, opened, `INSERT INTO work_part (id, work_id, media_ref, sort_key) VALUES (1, 1, 'movie', '0')`)
	syncExec(t, opened, `INSERT INTO desired_item (id, work_id, category_id, profile_id, state, satisfaction_kind, monitored, required_count) VALUES (1, 1, 7, 1, 'MISSING', 'SET', 1, 1)`)
	p := &process{library: opened}
	unit := coldstorage.ColdUnit{WorkID: 1, ItemID: 1, PartID: 1, Ref: "movie"}
	for _, monitored := range []bool{false, true} {
		if err := p.coldMonitor(ctx, unit, monitored); err != nil {
			t.Fatal(err)
		}
		item, err := library.NewDesired(opened).Get(ctx, 1)
		if err != nil || (item.Monitored != 0) != monitored {
			t.Errorf("monitored %t: item = %d, %v", monitored, item.Monitored, err)
		}
	}
}

// What the peer holds and the rules do not want is recorded as kept there; what it loses again is wanted as before; a
// title neither side has stays missing.
func TestColdNeverArrivedAndGone(t *testing.T) {
	ctx := t.Context()
	opened := openSyncLibrary(t)
	for id := 1; id <= 3; id++ {
		syncExec(t, opened, `INSERT INTO work (id, media_type, canonical_title, sort_title, added_at, updated_at) VALUES (?, 'movie', 'Film', 'film', 1, 1)`, id)
		syncExec(t, opened, `INSERT INTO work_external_id (work_id, provider, external_id, confidence, first_seen_at) VALUES (?, 'tmdb', ?, 1, 1)`, id, id)
		syncExec(t, opened, `INSERT INTO desired_item (id, work_id, category_id, profile_id, state, monitored, satisfaction_kind) VALUES (?, ?, 7, 1, 'MISSING', 1, 'SET')`, id, id)
	}
	// Film 3 is one the peer has no file of either.
	syncExec(t, opened, `INSERT INTO peer_work (peer_id, peer_work_id, work_id, synced_at, their_files, their_files_at) VALUES (4, 1, 1, 1, 1, 1), (4, 2, 2, 1, 1, 1), (4, 3, 3, 1, 0, 0)`)
	p := &process{library: opened}
	link := settings.PeerLibrary{PeerID: 4, CategoryID: 7, ColdNewDays: 30}
	now := clock.NewSystem().Now().Unix()
	ask := func(_ context.Context, item instancelink.Item) []federation.PeerHaving {
		added := int64(1)
		// Film 2 is new there: it belongs here and keeps being wanted.
		if item.ExternalIDs["tmdb"] == "2" {
			added = now
		}
		return []federation.PeerHaving{{PeerID: 4, Having: instancelink.Having{Files: []instancelink.HeldFile{{AddedAt: added, FileKey: instancelink.FileKey{Size: 10, QuickHash: "q"}}}}}}
	}
	if err := p.coldNeverArrived(ctx, link, ask); err != nil {
		t.Fatal(err)
	}
	elsewhere := func() []bool {
		var out []bool
		for id := int64(1); id <= 3; id++ {
			away, err := library.NewCold(opened).Elsewhere(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, away)
		}
		return out
	}
	monitored := func(id int64) bool {
		item, err := library.NewDesired(opened).Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return item.Monitored != 0
	}
	if got := elsewhere(); !slices.Equal(got, []bool{true, false, false}) || monitored(1) || !monitored(2) || !monitored(3) {
		t.Errorf("elsewhere = %v, monitored %t %t %t", got, monitored(1), monitored(2), monitored(3))
	}
	// Every list reads the one rule: away is its own status and never missing, wanted or unmonitored.
	for status, want := range map[string][]int64{"elsewhere": {1}, "missing": {2, 3}, "wanted": {2, 3}, "unmonitored": nil} {
		rows, err := library.NewWorks(opened).List(ctx, library.WorkFilter{MediaType: "movie", Status: status, Now: now}, library.WorkCursor{}, 10)
		if err != nil {
			t.Fatal(err)
		}
		var got []int64
		for _, row := range rows {
			got = append(got, row.ID)
			if row.Elsewhere != (row.ID == 1) {
				t.Errorf("status %s: work %d elsewhere = %t", status, row.ID, row.Elsewhere)
			}
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("status %s lists %v, want %v", status, got, want)
		}
	}
	// Something of it that no paired instance keeps and is still wanted makes it missing again.
	syncExec(t, opened, `INSERT INTO desired_item (id, work_id, category_id, profile_id, state, monitored) VALUES (9, 1, 8, 1, 'MISSING', 1)`)
	if got := elsewhere(); got[0] {
		t.Error("a title with a wanted part of its own counts as kept elsewhere")
	}
	syncExec(t, opened, `DELETE FROM desired_item WHERE id = 9`)
	syncExec(t, opened, `UPDATE peer_work SET their_files = 0 WHERE work_id = 1`)
	if err := p.coldForget(ctx, link); err != nil {
		t.Fatal(err)
	}
	if got := elsewhere(); got[0] || !monitored(1) {
		t.Errorf("after the peer lost it: elsewhere = %v, monitored %t", got, monitored(1))
	}
}
