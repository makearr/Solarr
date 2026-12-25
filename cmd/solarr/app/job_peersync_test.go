package app

import (
	"context"
	"database/sql"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/instancelink"
	"github.com/makearr/Solarr/migrations"
)

// otherSide is a paired instance holding these works, each changed at the place of its id.
type otherSide struct {
	works    []instancelink.Work
	followed []instancelink.Followed
}

func (o *otherSide) Changes(_ context.Context, _, after int64) ([]instancelink.ChangedWork, error) {
	var changed []instancelink.ChangedWork
	for _, work := range o.works {
		if work.ID > after {
			changed = append(changed, instancelink.ChangedWork{ID: work.ID, Seq: work.ID})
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
		execute(`INSERT INTO work_external_id (provider, external_id, work_id, first_seen_at) VALUES ('tmdb', ?, ?, 1)`, externalID, id)
		execute(`INSERT INTO desired_item (id, work_id, category_id, profile_id, state, monitored) VALUES (?, ?, 7, 1, 'MISSING', ?)`, id, id, monitored)
	}
	held(1, "10", 0)

	film := func(id int64, externalID string) instancelink.Work {
		return instancelink.Work{ID: id, MediaType: "movie", Title: "Film", ExternalIDs: map[string]string{"tmdb": externalID}, Monitored: true}
	}
	other := &otherSide{
		works:    []instancelink.Work{film(1, "10"), film(2, "20"), {ID: 3, MediaType: "movie"}, film(4, "40"), {ID: 5, MediaType: "tv", ExternalIDs: map[string]string{"tmdb": "50"}}},
		followed: []instancelink.Followed{{ExternalIDs: map[string]string{"tmdb": "900"}}},
	}
	var added []string
	next := int64(100)
	pass := peerSync{
		store: library.NewPeers(opened), remote: other, mediaType: "movie", sources: []string{"tvdb", "tmdb"}, personKind: "person", logger: slog.New(slog.DiscardHandler), now: 50,
		link: settings.PeerLibrary{PeerID: 3, CategoryID: 7, PeerCategoryID: 8},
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
	if !reflect.DeepEqual(added, []string{":tmdb:20", ":tmdb:40"}) || !monitored(1) {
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

	for range 2 {
		if err := pass.follow(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if !reflect.DeepEqual(added, []string{"person:tmdb:900"}) {
		t.Fatalf("followed %v", added)
	}
}

func TestParseCursor(t *testing.T) {
	for cursor, want := range map[string][2]int64{"": {0, 0}, "12:34": {12, 34}, "junk": {0, 0}} {
		if after, full := parseCursor(cursor); [2]int64{after, full} != want {
			t.Errorf("%q: %d %d", cursor, after, full)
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
