package app

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/instancelink"
	"github.com/makearr/Solarr/internal/service/federation"
)

// A series is judged episode by episode: what is being watched and the next five come, the rest stays with the peer.
func TestColdSeriesArrivesEpisodeByEpisode(t *testing.T) {
	ctx := t.Context()
	opened := openSyncLibrary(t)
	p := &process{library: opened}
	link := settings.PeerLibrary{PeerID: 4, CategoryID: 7, ColdNext: 5, ColdNewDays: 30, ColdWatchedDays: 7}
	now := clock.NewSystem().Now().Unix()
	old := now - 100*24*3600
	ref := func(episode int) string { return fmt.Sprintf("s01:e%02d", episode) }

	syncExec(t, opened, `INSERT INTO work (id, media_type, canonical_title, sort_title, added_at, updated_at) VALUES (1, 'tv', 'Series', 'series', 1, 1)`)
	syncExec(t, opened, `INSERT INTO work_external_id (work_id, provider, external_id, confidence, first_seen_at) VALUES (1, 'tmdb', '1', 1, 1)`)
	syncExec(t, opened, `INSERT INTO desired_item (id, work_id, media_ref, category_id, profile_id, state, monitored, satisfaction_kind, required_count) VALUES (1, 1, 's01', 7, 1, 'PARTIAL', 1, 'SET', 30)`)
	part := func(episode int) {
		syncExec(t, opened, `INSERT INTO work_part (id, work_id, media_ref, sort_key, monitored) VALUES (?, 1, ?, ?, 1)`, episode, ref(episode), ref(episode))
	}
	for episode := 1; episode <= 30; episode++ {
		part(episode)
	}
	// Only the third episode is here, and it is being watched.
	syncExec(t, opened, `INSERT INTO media_object (id, size_bytes, quick_hash, first_seen_at) VALUES (1, 10, 'q', 1)`)
	syncExec(t, opened, `INSERT INTO library_path (media_object_id, root_folder_id, rel_path, link_kind, is_primary, created_at) VALUES (1, 1, 'e03.mkv', 'copy', 1, 1)`)
	syncExec(t, opened, `INSERT INTO work_file (work_id, media_object_id, first_seen_at) VALUES (1, 1, 1)`)
	syncExec(t, opened, `INSERT INTO desired_item_file (desired_item_id, media_object_id, role, media_ref, added_at) VALUES (1, 1, 'primary', ?, ?)`, ref(3), old)
	syncExec(t, opened, `INSERT INTO playback_state (server_id, server_user_id, work_id, part_id, position_ms, last_played_at, updated_at) VALUES (1, 'u', 1, 3, 100, ?, 1)`, now)
	syncExec(t, opened, `INSERT INTO peer_work (peer_id, peer_work_id, work_id, synced_at, their_files, their_files_at) VALUES (4, 1, 1, 1, 30, 1)`)

	var files []instancelink.HeldFile
	held := func(episode int, added int64) {
		files = append(files, instancelink.HeldFile{MediaObjectID: int64(episode), AddedAt: added, Parts: []string{ref(episode)},
			FileKey: instancelink.FileKey{Size: int64(episode), QuickHash: ref(episode)}})
	}
	for episode := 1; episode <= 30; episode++ {
		held(episode, old)
	}
	answers := func() []federation.PeerHaving {
		return []federation.PeerHaving{{PeerID: 4, Having: instancelink.Having{Files: files}}}
	}
	// fetched is what one pass records, judges and asks the peer for, by episode.
	fetched := func() []string {
		if err := p.coldNeverArrived(ctx, link, func(context.Context, instancelink.Item) []federation.PeerHaving { return answers() }); err != nil {
			t.Fatal(err)
		}
		units, err := p.coldUnits(ctx, link)
		if err != nil {
			t.Fatal(err)
		}
		arrivals, err := p.coldApply(ctx, units)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, answer := range offered(answers(), 4, arrivals.refs[1]) {
			for _, file := range answer.Files {
				out = append(out, file.Parts...)
			}
		}
		// The preview shows the same set.
		_, arriving, _, err := coldView{p: p}.Preview(ctx, link)
		if err != nil {
			t.Fatal(err)
		}
		var shown []string
		for _, title := range arriving.Titles {
			shown = append(shown, title.Ref)
		}
		slices.Sort(shown)
		// One pass asks for so many; the preview lists all that will come.
		if !slices.Equal(shown[:min(len(shown), coldPerRun)], out) {
			t.Errorf("preview shows %v, asked for %v", shown, out)
		}
		return out
	}
	episodes := func(from, to int) []string {
		var out []string
		for episode := from; episode <= to; episode++ {
			out = append(out, ref(episode))
		}
		return out
	}

	// An answer naming only what is here leaves nothing with the peer.
	here := []federation.PeerHaving{{PeerID: 4, Having: instancelink.Having{Files: []instancelink.HeldFile{{Parts: []string{ref(3)}}}}}}
	if kept, _, err := (peerHunt{p: p}).keptAway(ctx, 1, link, here); err != nil || kept {
		t.Errorf("a part that is here counts as kept by the peer: %t %v", kept, err)
	}

	if got, want := fetched(), episodes(4, 8); !slices.Equal(got, want) {
		t.Fatalf("with the third in progress: %v, want %v", got, want)
	}
	rows, err := library.NewWorks(opened).List(ctx, library.WorkFilter{MediaType: "tv", Status: "missing", Now: now}, library.WorkCursor{}, 10)
	if err != nil || len(rows) != 0 {
		t.Errorf("a series with its hot episodes is missing: %+v %v", rows, err)
	}
	var wanted []string
	work, err := library.NewCold(opened).Work(ctx, 7, 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, piece := range work.Pieces {
		if piece.Monitored {
			wanted = append(wanted, piece.Ref)
		}
	}
	if !slices.Equal(wanted, episodes(3, 8)) {
		t.Errorf("monitored %v, want only what is here or coming", wanted)
	}

	syncExec(t, opened, `INSERT INTO playback_state (server_id, server_user_id, work_id, part_id, played, last_played_at, updated_at) VALUES (1, 'u', 1, 4, 1, ?, 1)`, now)
	if got, want := fetched(), episodes(4, 9); !slices.Equal(got, want) {
		t.Errorf("after the fourth is watched: %v, want %v", got, want)
	}

	part(31)
	held(31, now)
	syncExec(t, opened, `UPDATE peer_work SET their_files = 31`)
	if got, want := fetched(), append(episodes(4, 9), ref(31)); !slices.Equal(got, want) {
		t.Errorf("a new episode on the archive: %v, want %v", got, want)
	}

	// Nothing of it here yet and episodes on their way: wanted, not kept elsewhere.
	syncExec(t, opened, `DELETE FROM work_file`)
	if away, err := library.NewCold(opened).Elsewhere(ctx, 1); err != nil || away {
		t.Errorf("a series with episodes on their way reads as kept elsewhere: %t %v", away, err)
	}

	if err := library.NewCold(opened).SetPinned(ctx, 1, true); err != nil {
		t.Fatal(err)
	}
	// A pin brings all of it, a pass at a time.
	if got, want := fetched(), append(episodes(1, 2), episodes(4, 21)...); !slices.Equal(got, want) {
		t.Errorf("pinned: %v, want %v", got, want)
	}
	if _, arriving, _, err := (coldView{p: p}).Preview(ctx, link); err != nil || arriving.Files != 30 {
		t.Errorf("pinned preview: %d files, %v", arriving.Files, err)
	}
}
