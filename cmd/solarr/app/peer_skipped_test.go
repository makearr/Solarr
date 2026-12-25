package app

import (
	"context"
	"database/sql"
	"errors"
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

// What a pass passes over is listed with why; a title removed here comes back when it is asked for again.
func TestPeerSync_Skipped(t *testing.T) {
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
	held := func(id int64, externalID string) {
		execute(`INSERT INTO work (id, media_type, canonical_title, sort_title, added_at, updated_at) VALUES (?, 'movie', 'Held', 'held', 1, 1)`, id)
		execute(`INSERT INTO work_external_id (provider, external_id, work_id, first_seen_at) VALUES ('tmdb:movie', ?, ?, 1)`, externalID, id)
		execute(`INSERT INTO desired_item (id, work_id, category_id, profile_id, state, monitored) VALUES (?, ?, 7, 1, 'MISSING', 1)`, id, id)
	}
	film := func(id int64, title, externalID string) instancelink.Work {
		work := instancelink.Work{ID: id, MediaType: "movie", Title: title, Year: 2001, ExternalIDs: map[string]string{}}
		if externalID != "" {
			work.ExternalIDs["tmdb:movie"] = externalID
		}
		return work
	}
	other := &otherSide{works: []instancelink.Work{film(1, "Bare", ""), film(2, "Refused", "20"), film(3, "Taken", "30")}}
	refuse := true
	next := int64(100)
	peers := library.NewPeers(opened)
	pass := peerSync{
		store: peers, remote: other, mediaType: "movie", sources: []string{"tmdb"}, workKind: "movie", logger: slog.New(slog.DiscardHandler), now: 50,
		link:   settings.PeerLibrary{PeerID: 3, CategoryID: 7, PeerCategoryID: 8},
		addIDs: map[string][]media.AddID{"movie": {{Source: "tmdb", Key: "tmdb:movie"}}},
		add: func(_ context.Context, _, _, externalID string, _ bool) (int64, error) {
			if externalID == "20" && refuse {
				return 0, errors.New("no")
			}
			next++
			held(next, externalID)
			return next, nil
		},
	}
	run := func() {
		t.Helper()
		if _, err := pass.run(ctx, 0, func(int64) error { return nil }); err != nil {
			t.Fatal(err)
		}
	}
	listed := func() []library.PeerSkip {
		t.Helper()
		skips, err := peers.PeerSkips(ctx, 3, 7, "", 0, 10)
		if err != nil {
			t.Fatal(err)
		}
		return skips
	}
	run()
	want := []library.PeerSkip{
		{PeerWorkID: 1, Reason: library.SkipNoIDs, Title: "Bare", Year: 2001},
		{PeerWorkID: 2, Reason: library.SkipFailed, Title: "Refused", Year: 2001},
	}
	if got := listed(); !reflect.DeepEqual(got, want) {
		t.Errorf("after a pass %+v", got)
	}
	// Only what was removed here can be asked for.
	if err := peers.AskPeerSkipAgain(ctx, 3, 7, 2); !errors.Is(err, library.ErrNoSkip) {
		t.Errorf("asking for a failed one = %v", err)
	}
	refuse = false
	run()
	if got := listed(); !reflect.DeepEqual(got, want[:1]) {
		t.Errorf("once it was added %+v", got)
	}

	// A person removes the taken title: listed at once, and no later pass brings it back.
	taken, _, err := peers.LocalWorks(ctx, "movie", map[string]string{"tmdb:movie": "30"}, 7)
	if err != nil || len(taken) != 1 {
		t.Fatalf("taken %v %v", taken, err)
	}
	if _, err := library.NewIdentity(opened).RemoveWork(ctx, taken[0], true); err != nil {
		t.Fatal(err)
	}
	removed := library.PeerSkip{PeerWorkID: 3, Reason: library.SkipDeclined, Title: "Held", Year: 0}
	if got := listed(); len(got) != 2 || !reflect.DeepEqual(got[1], removed) {
		t.Errorf("after removing %+v", got)
	}
	run()
	if got := listed(); len(got) != 2 || got[1].Reason != library.SkipDeclined {
		t.Errorf("after another pass %+v", got)
	}
	before := next
	var counts federation.SyncCounts
	if err := pass.again(ctx, &counts); err != nil || next != before {
		t.Errorf("unasked it was added again: %v", err)
	}
	if err := peers.AskPeerSkipAgain(ctx, 3, 7, 3); err != nil {
		t.Fatal(err)
	}
	if err := pass.again(ctx, &counts); err != nil || next != before+1 || counts.Added != 1 {
		t.Errorf("asked: %v, added %d, %+v", err, next-before, counts)
	}
	if got := listed(); !reflect.DeepEqual(got, want[:1]) {
		t.Errorf("after adding again %+v", got)
	}
	// One the peer no longer has is forgotten.
	execute(`INSERT INTO peer_skip (peer_id, category_id, peer_work_id, reason, title, again, at) VALUES (3, 7, 99, 'declined', 'Gone', 1, 1)`)
	if err := pass.again(ctx, &counts); err != nil || !reflect.DeepEqual(listed(), want[:1]) {
		t.Errorf("gone there: %v %+v", err, listed())
	}
}
