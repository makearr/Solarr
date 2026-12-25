package app

import (
	"context"
	"database/sql"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/platform/instancelink"
)

func TestMergeWatch(t *testing.T) {
	rows := []library.WatchRow{
		{ServerID: 1, ServerUserID: "a", WorkID: 5, Played: true, PlayCount: 2, PositionMS: 10, UpdatedAt: 100, LastPlayedAt: 90},
		{ServerID: 2, ServerUserID: "b", WorkID: 5, PlayCount: 1, PositionMS: 20, UpdatedAt: 200, LastPlayedAt: 150},
		{ServerID: 2, ServerUserID: "nobody", WorkID: 5, Played: true, UpdatedAt: 300},
	}
	got := mergeWatch(rows, map[watchAccount]int64{{1, "a"}: 7, {2, "b"}: 7})
	want := []instancelink.Watch{{UserID: 7, Played: true, PlayCount: 2, PositionMS: 20, UpdatedAt: 200, LastPlayedAt: 150}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("merged %+v", got)
	}
}

func TestPeerWatch(t *testing.T) {
	ctx := t.Context()
	opened := openSyncLibrary(t)
	if err := opened.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		for _, statement := range []string{
			`INSERT INTO work (id, media_type, canonical_title, sort_title, added_at, updated_at) VALUES (1, 'tv', 'Show', 'show', 1, 1)`,
			`INSERT INTO work_external_id (provider, external_id, work_id, first_seen_at) VALUES ('tmdb', '10', 1, 1)`,
			`INSERT INTO desired_item (work_id, category_id, profile_id, state) VALUES (1, 7, 1, 'MISSING')`,
			`INSERT INTO work_part (id, work_id, media_ref, sort_key, title, monitored) VALUES (4, 1, 's01e01', '1', 'Pilot', 1)`,
		} {
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	row := func(user int64, ref string, at int64) instancelink.Watch {
		return instancelink.Watch{UserID: user, ExternalIDs: map[string]string{"tmdb": "10"}, MediaRef: ref, Played: true, UpdatedAt: at}
	}
	var asked []int64
	watch := peerWatch{
		store: library.NewPeers(opened), play: library.NewPlayback(opened), mediaType: "tv",
		link:  settings.PeerLibrary{PeerID: 3, CategoryID: 7, PeerCategoryID: 8},
		users: []settings.PeerUser{{PeerUserID: 1, UserID: 21}, {PeerUserID: 2}},
		watched: func(_ context.Context, since, _ int64) (instancelink.WatchPage, error) {
			asked = append(asked, since)
			return instancelink.WatchPage{Rows: []instancelink.Watch{row(1, "s01e01", 50), row(1, "s09e09", 60), row(2, "s01e01", 70)}}, nil
		},
	}
	for range 2 {
		if err := watch.run(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if !reflect.DeepEqual(asked, []int64{0, 70}) {
		t.Errorf("asked since %v", asked)
	}
	var server, work, part int64
	var user string
	var count int
	if err := opened.Read().QueryRowContext(ctx, `SELECT COUNT(*), MAX(server_id), MAX(server_user_id), MAX(work_id), MAX(part_id) FROM playback_state`).Scan(&count, &server, &user, &work, &part); err != nil {
		t.Fatal(err)
	}
	if count != 1 || server != -3 || user != "21" || work != 1 || part != 4 {
		t.Fatalf("stored %d: %d %s %d %d", count, server, user, work, part)
	}
	// Rows taken over are never told on.
	rows, _, err := library.NewPeers(opened).Watched(ctx, 7, 0, 0)
	if err != nil || len(rows) != 0 {
		t.Fatalf("echoed %+v, %v", rows, err)
	}
}
