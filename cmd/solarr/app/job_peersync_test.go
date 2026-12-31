package app

import (
	"context"
	"database/sql"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/instancelink"
	"github.com/makearr/Solarr/internal/service/federation"
	"github.com/makearr/Solarr/migrations"
)

// otherSide is a paired instance holding these works, each changed at the place of its id.
type otherSide struct {
	works    []instancelink.Work
	followed []instancelink.Followed
	removals []instancelink.Removal
	send     bool
}

func (o *otherSide) Removals(_ context.Context, _, after int64) ([]instancelink.Removal, error) {
	return slices.DeleteFunc(slices.Clone(o.removals), func(one instancelink.Removal) bool { return one.Seq <= after }), nil
}

func (o *otherSide) Changes(_ context.Context, _, after int64) ([]instancelink.ChangedWork, error) {
	var changed []instancelink.ChangedWork
	for _, work := range o.works {
		if work.ID > after {
			changed = append(changed, instancelink.ChangedWork{ID: work.ID, Seq: work.ID, Send: o.send})
		}
	}
	return changed, nil
}

func (o *otherSide) Works(_ context.Context, _ int64, ids []int64) ([]instancelink.Work, error) {
	return slices.DeleteFunc(slices.Clone(o.works), func(work instancelink.Work) bool { return !slices.Contains(ids, work.ID) }), nil
}

func (o *otherSide) Followed(context.Context, int64) ([]instancelink.Followed, error) {
	return o.followed, nil
}

func TestPeerSync(t *testing.T) {
	ctx := t.Context()
	opened := openSyncLibrary(t)
	execute := func(statement string, args ...any) {
		t.Helper()
		if err := opened.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, statement, args...)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	held := func(id int64, externalID string, monitored int) {
		execute(`INSERT INTO work (id, media_type, canonical_title, sort_title, added_at, updated_at) VALUES (?, 'movie', 'Film', 'film', 1, 1)`, id)
		execute(`INSERT INTO work_external_id (provider, external_id, work_id, first_seen_at) VALUES ('tmdb:movie', ?, ?, 1)`, externalID, id)
		execute(`INSERT INTO desired_item (id, work_id, category_id, profile_id, state, monitored) VALUES (?, ?, 7, 1, 'MISSING', ?)`, id, id, monitored)
	}
	held(1, "10", 0)

	film := func(id int64, externalID string) instancelink.Work {
		return instancelink.Work{ID: id, MediaType: "movie", Title: "Film", ExternalIDs: map[string]string{"tmdb:movie": externalID}, Monitored: true}
	}
	other := &otherSide{
		works:    []instancelink.Work{film(1, "10"), film(2, "20"), {ID: 3, MediaType: "movie"}, film(4, "40"), {ID: 5, MediaType: "tv", ExternalIDs: map[string]string{"tmdb:movie": "50"}}},
		followed: []instancelink.Followed{{ExternalIDs: map[string]string{"tmdb": "900"}}},
	}
	var added []string
	next := int64(100)
	pass := peerSync{
		store: library.NewPeers(opened), remote: other, mediaType: "movie", sources: []string{"tvdb", "tmdb"}, workKind: "movie", personKind: "person", logger: slog.New(slog.DiscardHandler), now: 50,
		link:   settings.PeerLibrary{PeerID: 3, CategoryID: 7, PeerCategoryID: 8},
		addIDs: map[string][]media.AddID{"movie": {{Source: "tmdb", Key: "tmdb:movie"}}, "person": {{Source: "tmdb", Key: "tmdb"}}},
		add: func(_ context.Context, kind, provider, externalID string, _ bool) (int64, error) {
			added = append(added, kind+":"+provider+":"+externalID)
			if kind != "" {
				return 0, nil
			}
			next++
			held(next, externalID, 1)
			return next, nil
		},
	}
	var places []int64
	moved := func(place int64) error { places = append(places, place); return nil }
	monitored := func(item int) bool {
		var on bool
		if err := opened.Read().QueryRowContext(ctx, `SELECT monitored FROM desired_item WHERE id = ?`, item).Scan(&on); err != nil {
			t.Fatal(err)
		}
		return on
	}

	counts, err := pass.run(ctx, 0, moved)
	if err != nil || counts.Added != 2 || counts.Updated != 1 || counts.NoIDs != 1 || !reflect.DeepEqual(places, []int64{5}) {
		t.Fatalf("first pass %+v %v %v", counts, places, err)
	}
	if !reflect.DeepEqual(added, []string{":tmdb:movie:20", ":tmdb:movie:40"}) || !monitored(1) {
		t.Fatalf("added %v, monitored %v", added, monitored(1))
	}

	// Switched off and removed here: neither comes back.
	execute(`UPDATE desired_item SET monitored = 0 WHERE id = 1`)
	execute(`DELETE FROM desired_item WHERE work_id = 101`)
	execute(`DELETE FROM work WHERE id = 101`)
	added = nil
	counts, err = pass.run(ctx, 0, moved)
	if err != nil || counts.Added != 0 || counts.Updated != 2 || counts.Declined != 1 || len(added) != 0 || monitored(1) {
		t.Fatalf("second pass %+v %v %v %v", counts, added, monitored(1), err)
	}
	// Added again by hand, it is synced again.
	held(200, "20", 1)
	counts, err = pass.run(ctx, 0, moved)
	if err != nil || counts.Updated != 3 || counts.Declined != 0 {
		t.Fatalf("after adding by hand %+v %v", counts, err)
	}

	// A removal there: nothing while the pair does not take removals, and only a paired work of this library alone.
	var gone []int64
	pass.remove = func(_ context.Context, workID int64) error {
		gone = append(gone, workID)
		_, err := library.NewIdentity(opened).RemoveWork(ctx, workID, false)
		return err
	}
	held(300, "300", 1)
	held(400, "400", 1)
	other.removals = []instancelink.Removal{{Seq: 1, ExternalIDs: map[string]string{"tmdb:movie": "10"}}, {Seq: 2, ExternalIDs: map[string]string{"tmdb:movie": "40"}},
		{Seq: 3, ExternalIDs: map[string]string{"tmdb:movie": "300"}}, {Seq: 4, ExternalIDs: map[string]string{"tmdb:movie": "400"}}}
	execute(`INSERT INTO peer_work (peer_id, peer_work_id, work_id, their_seq, synced_at) VALUES (3, 30, 400, 1, 1)`)
	execute(`INSERT INTO desired_item (work_id, category_id, profile_id, state) VALUES (400, 9, 1, 'MISSING')`)
	var tally federation.SyncCounts
	if place, err := pass.removals(ctx, 0, false, &tally); err != nil || place != 4 || len(gone) != 0 {
		t.Fatalf("switched off: %d %v %v", place, gone, err)
	}
	if place, err := pass.removals(ctx, 0, true, &tally); err != nil || place != 4 || !reflect.DeepEqual(gone, []int64{1, 102}) || tally.Removed != 2 {
		t.Fatalf("applied: %d %v %+v %v", place, gone, tally, err)
	}
	// Followed, not decided here: added again there, it comes back.
	added = nil
	counts, err = pass.run(ctx, 0, moved)
	if err != nil || !slices.Contains(added, ":tmdb:movie:10") || !slices.Contains(added, ":tmdb:movie:40") {
		t.Fatalf("back again %+v %v %v", counts, added, err)
	}
	added = nil

	for range 2 {
		if err := pass.follow(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if !reflect.DeepEqual(added, []string{"person:tmdb:900"}) {
		t.Fatalf("followed %v", added)
	}
}

// Files are taken only for what the peer asks to send, and only for changes since the last pass.
func TestPeerSync_Sent(t *testing.T) {
	opened := openSyncLibrary(t)
	if err := opened.Write(t.Context(), store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		for _, statement := range []string{
			`INSERT INTO work (id, media_type, canonical_title, sort_title, added_at, updated_at) VALUES (1, 'movie', 'One', 'one', 1, 1), (2, 'movie', 'Two', 'two', 1, 1)`,
			`INSERT INTO work_external_id (provider, external_id, work_id, first_seen_at) VALUES ('tmdb:movie', '1', 1, 1), ('tmdb:movie', '2', 2, 1)`,
			`INSERT INTO desired_item (id, work_id, category_id, profile_id, state) VALUES (1, 1, 7, 1, 'MISSING'), (2, 2, 7, 1, 'MISSING')`,
		} {
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	other := &otherSide{works: []instancelink.Work{
		{ID: 1, MediaType: "movie", ExternalIDs: map[string]string{"tmdb:movie": "1"}},
		{ID: 2, MediaType: "movie", ExternalIDs: map[string]string{"tmdb:movie": "2"}, Files: 1, FilesAt: 100},
	}}
	var taken []int64
	pass := peerSync{
		store: library.NewPeers(opened), remote: other, mediaType: "movie", logger: slog.New(slog.DiscardHandler),
		link: settings.PeerLibrary{PeerID: 3, CategoryID: 7, PeerCategoryID: 8}, sentOnly: true,
		took: func(_ context.Context, items []int64) { taken = append(taken, items...) },
	}
	// In order: not asked for; a full pass; sent but the file last seen there is the same, as after a change of the
	// title alone; sent with a newer file.
	for _, one := range []struct {
		send    bool
		after   int64
		filesAt int64
		want    []int64
	}{{false, 1, 100, nil}, {true, 0, 100, nil}, {true, 1, 100, nil}, {true, 1, 200, []int64{2}}, {true, 1, 200, nil}} {
		other.works[1].FilesAt = one.filesAt
		other.send, taken = one.send, nil
		if _, err := pass.run(t.Context(), one.after, func(int64) error { return nil }); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(taken, one.want) {
			t.Errorf("send %v after %d, file of %d: took %v, want %v", one.send, one.after, one.filesAt, taken, one.want)
		}
	}
}

func TestParseCursor(t *testing.T) {
	for cursor, want := range map[string][3]int64{"": {}, "12:34": {12, 34, 0}, "12:34:5": {12, 34, 5}, "junk": {}, "1:2:3:4": {}} {
		if after, full, gone := parseCursor(cursor); [3]int64{after, full, gone} != want {
			t.Errorf("%q: %d %d %d", cursor, after, full, gone)
		}
	}
}

func TestDuePairs(t *testing.T) {
	links := []settings.PeerLibrary{
		{CategoryID: 1, Direction: settings.PeerDirectionPull}, {CategoryID: 2, Direction: settings.PeerDirectionServe},
		{CategoryID: 3, Direction: settings.PeerDirectionBoth}, {CategoryID: 4, Direction: settings.PeerDirectionOff},
	}
	if got := duePairs(true, links); !reflect.DeepEqual(got, []settings.PeerLibrary{links[0], links[2]}) {
		t.Errorf("due %+v", got)
	}
	if got := duePairs(false, links); got != nil {
		t.Errorf("an instance taking no changes reads %+v", got)
	}
}

// A wave past both ten works and a twentieth of the library waits as a whole for a person.
func TestPeerSync_LargeRemovalsWait(t *testing.T) {
	for name, one := range map[string]struct {
		library, removed int
		keep             bool
		wantHeld         bool
	}{
		"ten of few":          {20, 10, false, false},
		"eleven of few":       {20, 11, false, true},
		"a twentieth of many": {400, 20, false, false},
		"past a twentieth":    {400, 21, false, true},
		"kept":                {20, 11, true, true},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			opened := openSyncLibrary(t)
			other := &otherSide{}
			var gone []int64
			pass := peerSync{
				store: library.NewPeers(opened), remote: other, mediaType: "movie", logger: slog.New(slog.DiscardHandler),
				link: settings.PeerLibrary{PeerID: 3, CategoryID: 7, PeerCategoryID: 8},
				remove: func(_ context.Context, workID int64) error {
					gone = append(gone, workID)
					_, err := library.NewIdentity(opened).RemoveWork(ctx, workID, false)
					return err
				},
			}
			if err := opened.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
				for id := 1; id <= one.library; id++ {
					for _, statement := range []string{
						`INSERT INTO work (id, media_type, canonical_title, sort_title, added_at, updated_at) VALUES (?1, 'movie', 'Film', 'film', 1, 1)`,
						`INSERT INTO work_external_id (provider, external_id, work_id, first_seen_at) VALUES ('tmdb', CAST(?1 AS TEXT), ?1, 1)`,
						`INSERT INTO desired_item (work_id, category_id, profile_id, state) VALUES (?1, 7, 1, 'MISSING')`,
						`INSERT INTO peer_work (peer_id, peer_work_id, work_id, their_seq, synced_at) VALUES (3, ?1, ?1, 1, 1)`,
					} {
						if _, err := tx.ExecContext(ctx, statement, id); err != nil {
							return err
						}
					}
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			removal := func(seq int) instancelink.Removal {
				return instancelink.Removal{Seq: int64(seq), ExternalIDs: map[string]string{"tmdb": strconv.Itoa(seq)}}
			}
			for seq := 1; seq <= one.removed; seq++ {
				other.removals = append(other.removals, removal(seq))
			}
			var counts federation.SyncCounts
			run := func(after int64) int64 {
				t.Helper()
				place, err := pass.removals(ctx, after, true, &counts)
				if err != nil {
					t.Fatal(err)
				}
				return place
			}
			place := run(0)
			if !one.wantHeld {
				if place != int64(one.removed) || len(gone) != one.removed {
					t.Fatalf("followed %d at %d", len(gone), place)
				}
				return
			}
			held, err := pass.store.HeldRemovals(ctx)
			if err != nil || place != 0 || len(gone) != 0 || len(held) != 1 || held[0].Works != int64(one.removed) {
				t.Fatalf("held %+v at %d, gone %d, %v", held, place, len(gone), err)
			}
			// A small later wave waits behind the big one, and is decided with it.
			other.removals = append(other.removals, removal(one.removed+1))
			if place = run(0); place != 0 || len(gone) != 0 {
				t.Fatalf("slipped through: %v", gone)
			}
			// Removed by hand meanwhile, the wave is small; it still waits for the answer.
			for work := int64(1); work <= 3; work++ {
				if _, err := library.NewIdentity(opened).RemoveWork(ctx, work, false); err != nil {
					t.Fatal(err)
				}
			}
			if place = run(0); place != 0 || len(gone) != 0 {
				t.Fatalf("a shrunk wave went through: %v", gone)
			}
			decision := library.HoldRemove
			if one.keep {
				decision = library.HoldKeep
			}
			if waited, err := pass.store.DecideRemovals(ctx, 3, 7, 8, decision); err != nil || !waited {
				t.Fatal(waited, err)
			}
			place = run(0)
			want := one.removed + 1 - 3
			if one.keep {
				want = 0
			}
			held, err = pass.store.HeldRemovals(ctx)
			if err != nil || place != int64(one.removed+1) || len(gone) != want || len(held) != 0 {
				t.Fatalf("after %s: at %d, gone %d, %+v %v", decision, place, len(gone), held, err)
			}
			// What was kept is not asked about again.
			gone = nil
			if run(0); len(gone) != 0 {
				t.Fatalf("asked again: %v", gone)
			}
		})
	}
}

func openSyncLibrary(t *testing.T) *store.Store {
	t.Helper()
	ctx := t.Context()
	directory := t.TempDir()
	opened, err := store.Open(ctx, clock.NewSystem(), store.Config{Name: "library", Path: filepath.Join(directory, "library.db"), Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = opened.Close() })
	owner, err := migrations.Library()
	if err != nil {
		t.Fatal(err)
	}
	backups := filepath.Join(directory, "backups")
	if err := os.MkdirAll(backups, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(ctx, opened, backups, owner); err != nil {
		t.Fatal(err)
	}
	return opened
}

// A pair only the other side linked is told too, once it has read; a serving pair is told once.
func TestNoticeTargets(t *testing.T) {
	links := []settings.PeerLibrary{
		{PeerID: 1, CategoryID: 7, PeerCategoryID: 8, Direction: settings.PeerDirectionServe},
		{PeerID: 1, CategoryID: 9, PeerCategoryID: 4, Direction: settings.PeerDirectionPull},
	}
	got := noticeTargets(links, []federation.Pair{{PeerID: 1, CategoryID: 7}, {PeerID: 2, CategoryID: 3}})
	want := []federation.Pair{{PeerID: 1, CategoryID: 7, PeerCategoryID: 8}, {PeerID: 2, CategoryID: 3}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("told %+v", got)
	}
	if !pullsFrom(links, 1) || pullsFrom(links[:1], 1) || pullsFrom(links, 2) {
		t.Error("which peers are read from")
	}
}

func TestMayHear(t *testing.T) {
	server := newGoldenServer(t)
	server.seedLibraries(t)
	p := server.process
	stranger, err := p.cache.CreateUser(t.Context(), clock.NewSystem(), "stranger", "x", settings.RoleUser)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := p.cache.Snapshot()
	category := snapshot.Categories()[0].ID
	var admin int64
	for _, user := range snapshot.Users() {
		if user.Role == settings.RoleAdmin {
			admin = user.ID
		}
	}
	paired := settings.Peer{State: settings.PeerActive, AcceptsChanges: true}
	for name, one := range map[string]struct {
		peer   settings.Peer
		online bool
		owner  int64
		want   bool
	}{
		"hears":            {paired, true, admin, true},
		"offline":          {paired, false, admin, false},
		"takes no changes": {settings.Peer{State: settings.PeerActive}, true, admin, false},
		"not active":       {settings.Peer{State: settings.PeerWaiting, AcceptsChanges: true}, true, admin, false},
		"may not read":     {paired, true, stranger.ID, false},
		"no such owner":    {paired, true, 9999, false},
	} {
		if got := mayHear(snapshot, one.peer, one.online, one.owner, category); got != one.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

// Episodes switched on there are switched on here; ones switched off here stay off.
func TestPeerSync_Parts(t *testing.T) {
	ctx := t.Context()
	opened := openSyncLibrary(t)
	syncExec(t, opened, `INSERT INTO work (id, media_type, canonical_title, sort_title, added_at, updated_at) VALUES (1, 'tv', 'Show', 'show', 1, 1)`)
	syncExec(t, opened, `INSERT INTO work_external_id (provider, external_id, work_id, first_seen_at) VALUES ('tvdb', '10', 1, 1)`)
	for id, ref := range []string{"s01:e01", "s01:e02"} {
		syncExec(t, opened, `INSERT INTO work_part (id, work_id, media_ref, monitored) VALUES (?, 1, ?, 0)`, id+1, ref)
		syncExec(t, opened, `INSERT INTO work_part_external_id (provider, external_id, part_id) VALUES ('tvdb:episode', ?, ?)`, ref, id+1)
	}
	syncExec(t, opened, `INSERT INTO desired_item (id, work_id, category_id, profile_id, state, monitored, satisfaction_kind, media_ref) VALUES (1, 1, 7, 1, 'MISSING', 0, 'SET', 's01')`)
	monitored := func() (parts [2]int, item int) {
		for id := range parts {
			if err := opened.Read().QueryRowContext(ctx, `SELECT monitored FROM work_part WHERE id = ?`, id+1).Scan(&parts[id]); err != nil {
				t.Fatal(err)
			}
		}
		if err := opened.Read().QueryRowContext(ctx, `SELECT monitored FROM desired_item WHERE id = 1`).Scan(&item); err != nil {
			t.Fatal(err)
		}
		return parts, item
	}
	theirs := func(first, second bool) []instancelink.Part {
		return []instancelink.Part{
			{Ref: "s01:e01", ExternalIDs: map[string]string{"tvdb:episode": "s01:e01"}, Monitored: first},
			{Ref: "s01:e02", ExternalIDs: map[string]string{"tvdb:episode": "s01:e02"}, Monitored: second},
		}
	}
	other := &otherSide{works: []instancelink.Work{{ID: 4, MediaType: "tv", ExternalIDs: map[string]string{"tvdb": "10"}, Monitored: true}}}
	pass := peerSync{
		store: library.NewPeers(opened), remote: other, mediaType: "tv", logger: slog.New(slog.DiscardHandler),
		link:         settings.PeerLibrary{PeerID: 3, CategoryID: 7, PeerCategoryID: 8},
		monitorParts: library.NewDesired(opened).SetPartsMonitored,
	}
	run := func(first, second bool) {
		t.Helper()
		other.works[0].Parts = theirs(first, second)
		if _, err := pass.run(ctx, 0, func(int64) error { return nil }); err != nil {
			t.Fatal(err)
		}
	}
	check := func(when string, want [2]int, item int) {
		t.Helper()
		if parts, got := monitored(); parts != want || got != item {
			t.Errorf("%s: parts %v, season %d", when, parts, got)
		}
	}
	run(true, false)
	check("first look", [2]int{1, 0}, 1)
	// Switched off here, and unchanged there.
	if err := library.NewDesired(opened).SetPartsMonitored(ctx, 1, []int64{1}, false); err != nil {
		t.Fatal(err)
	}
	run(true, false)
	check("off here stays off", [2]int{0, 0}, 0)
	run(true, true)
	check("switched on there", [2]int{0, 1}, 1)
	other.works[0].Monitored = false
	run(false, false)
	other.works[0].Monitored = true
	run(true, true)
	check("an unmonitored title says nothing", [2]int{0, 1}, 1)

	shared, err := library.NewPeers(opened).SharedWorks(ctx, 7, []int64{1})
	if err != nil || len(shared) != 1 || len(shared[0].Parts) != 2 || shared[0].Parts[1].ExternalIDs["tvdb:episode"] != "s01:e02" || !shared[0].Parts[1].Monitored {
		t.Errorf("sent %+v %v", shared, err)
	}
}
