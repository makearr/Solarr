package music_test

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/acquiring/indexer"
	"github.com/makearr/Solarr/internal/acquiring/judge"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/media/music"
)

// recordRelease notes the release files came in, as an import does.
func recordRelease(t *testing.T, writer *store.Store, revision int64, title string, objects ...int64) {
	t.Helper()
	if err := writer.Write(t.Context(), store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		for _, object := range objects {
			if err := librarydb.New(tx).UpsertMediaObjectRelease(ctx, librarydb.UpsertMediaObjectReleaseParams{
				MediaObjectID: object, ReleaseTitle: title, Source: "cd", ReleaseGroup: "GROUP", Revision: revision, GrabbedAt: 1,
			}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("record release: %v", err)
	}
}

// A repack in the same quality replaces a file whose original release is on record, and never one of unknown origin.
func TestSearchItem_ARepackBeatsOnlyARecordedOriginal(t *testing.T) {
	for name, test := range map[string]struct {
		known bool
		want  string
	}{"recorded": {true, "ACCEPT"}, "unknown": {false, "REJECT"}} {
		t.Run(name, func(t *testing.T) {
			env := newSearchTestEnv(t)
			item := env.createSearchableWork(t, "Nosi Zada", "Devokavur", 2001, losslessFirstRules)
			physical := library.NewPhysical(env.library)
			registered, err := physical.RegisterBatch(t.Context(), 1, []library.PhysicalFile{
				{RelPath: "Nosi Zada/Devokavur/01.mp3", SizeBytes: 1, QuickHash: "h1", FirstSeenAt: time.Unix(1, 0)},
			})
			if err != nil {
				t.Fatalf("RegisterBatch: %v", err)
			}
			object := registered[0].MediaObjectID
			if err := env.library.Write(t.Context(), store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
				return librarydb.New(tx).AttachFile(ctx, librarydb.AttachFileParams{DesiredItemID: item.ID, MediaObjectID: object, Role: "primary", MediaRef: "1", AddedAt: 1})
			}); err != nil {
				t.Fatalf("AttachFile: %v", err)
			}
			if err := physical.RecordMeasured(t.Context(), object, library.AttributeClaim{AudioCodec: "mp3", Container: "mp3"},
				library.MeasuredScalars{AudioBitrate: 320_000, OverallBitrate: 320_000}, "", 1); err != nil {
				t.Fatalf("RecordMeasured: %v", err)
			}
			if test.known {
				recordRelease(t, env.library, 1, "Nosi Zada-Devokavur-2001-MP3-320-GROUP", object)
			}
			if err := library.NewDesired(env.library).SetAlbumState(t.Context(), item.ID, music.ItemStateUpgradable, 1); err != nil {
				t.Fatalf("SetAlbumState: %v", err)
			}
			searcher := &fakeIndexerSearcher{responses: func(indexer.SearchRequest) ([]indexer.RawItem, error) {
				return []indexer.RawItem{
					rawItem("guid-same", "Nosi Zada-Devokavur-2001-MP3-320-GROUP"),
					rawItem("guid-repack", "Nosi Zada-Devokavur-REPACK-2001-MP3-320-GROUP"),
				}, nil
			}}
			result, err := env.search().SearchItem(t.Context(), item.ID, []music.IndexerConn{{ID: 1, Impl: "newznab", Client: searcher}}, env.clock.Now())
			if err != nil {
				t.Fatalf("SearchItem: %v", err)
			}
			outcomes := map[string]string{}
			for _, decision := range result.Decisions {
				outcomes[decision.ReleaseCandidate.GUID] = decision.Decision.Outcome
			}
			if want := map[string]string{"guid-same": "REJECT", "guid-repack": test.want}; !reflect.DeepEqual(outcomes, want) {
				t.Errorf("outcomes = %v, want %v", outcomes, want)
			}
		})
	}
}

// What the search grabbed for being a repack is placed; the same quality without a word of it is still refused.
func TestCommitMatchedUnit_ARepackOfARecordedReleaseIsPlaced(t *testing.T) {
	env := newUpgradeEnv(t, 128)
	held, err := library.NewDesired(env.search.library).MeasuredFiles(t.Context(), env.item.WorkID)
	if err != nil || len(held) != 2 {
		t.Fatalf("held files = %v, %v", held, err)
	}
	recordRelease(t, env.search.library, 1, "Mirela Tovan-Pale Harbour-2011-MP3-128-GROUP", held[0].MediaObjectID, held[1].MediaObjectID)
	files := []arrival{{track: 1, codec: "mp3", kbps: 128}, {track: 2, codec: "mp3", kbps: 128}}

	env.releaseTitle = "Mirela Tovan-Pale Harbour-2011-MP3-128-GROUP"
	var refused *batch.RejectedError
	if _, err := env.commit(t, "again", files); !errors.As(err, &refused) {
		t.Fatalf("the same release again: err = %v, want a RejectedError", err)
	}
	env.releaseTitle = "Mirela Tovan-Pale Harbour-REPACK-2011-MP3-128-GROUP"
	placed, err := env.commit(t, "repack", files)
	if err != nil || len(placed.MediaObjectIDs) != 2 {
		t.Fatalf("repack: placed %v, %v; want both tracks", placed.MediaObjectIDs, err)
	}
}

// The check after the import settles the contest the same way: the repack stays and the original goes.
func TestCutoffJob_ADownloadedRepackReplacesTheRecordedOriginal(t *testing.T) {
	env, item, owned, fromDownload := replacementAlbum(t, "mp3", "mp3")
	recordRelease(t, env.library, 1, "Nosi Zada-Devokavur-2001-MP3-320-GROUP", owned)
	recordRelease(t, env.library, 2, "Nosi Zada-Devokavur-REPACK-2001-MP3-320-GROUP", fromDownload)
	if got, want := runReplacement(t, env, item), map[int64]bool{owned: true}; !reflect.DeepEqual(got, want) {
		t.Errorf("recycled %v, want the original as replaced %v", got, want)
	}
}

func TestReleaseFactsOf_ReadsAMusicRelease(t *testing.T) {
	for title, want := range map[string]batch.ReleaseFacts{
		"Nosi Zada-Devokavur-REPACK-CD-FLAC-2001-GROUP": {Source: "cd", Group: "GROUP", Revision: 2},
		"Nosi Zada - Devokavur":                         {},
		"Music":                                         {},
	} {
		got, ok := music.Importer{}.ReleaseFactsOf(title)
		if got != want || ok != (want != batch.ReleaseFacts{}) {
			t.Errorf("%q = %+v, %v; want %+v", title, got, ok, want)
		}
	}
}

// An album that arrived two hours ago takes a proper of the same quality and nothing else from a search nobody asked
// for; a person's own search holds nothing back (B3).
func TestSearchItem_ANewAlbumWaitsUnlessAProperOrAskedFor(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Nosi Zada", "Devokavur", 2001, losslessFirstRules)
	physical := library.NewPhysical(env.library)
	recent := env.clock.Now().Add(-2 * time.Hour)
	registered, err := physical.RegisterBatch(t.Context(), 1, []library.PhysicalFile{
		{RelPath: "Nosi Zada/Devokavur/01.mp3", SizeBytes: 1, QuickHash: "h1", FirstSeenAt: recent},
	})
	if err != nil {
		t.Fatalf("RegisterBatch: %v", err)
	}
	object := registered[0].MediaObjectID
	if err := env.library.Write(t.Context(), store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO work_arrival (work_id, arrived_at) VALUES (?, ?)", item.WorkID, recent.Unix()); err != nil {
			return err
		}
		return librarydb.New(tx).AttachFile(ctx, librarydb.AttachFileParams{DesiredItemID: item.ID, MediaObjectID: object, Role: "primary", MediaRef: "1", AddedAt: recent.Unix()})
	}); err != nil {
		t.Fatalf("AttachFile: %v", err)
	}
	if err := physical.RecordMeasured(t.Context(), object, library.AttributeClaim{AudioCodec: "mp3", Container: "mp3"},
		library.MeasuredScalars{AudioBitrate: 320_000, OverallBitrate: 320_000}, "", 1); err != nil {
		t.Fatalf("RecordMeasured: %v", err)
	}
	recordRelease(t, env.library, 1, "Nosi Zada-Devokavur-2001-MP3-320-GROUP", object)
	if err := library.NewDesired(env.library).SetAlbumState(t.Context(), item.ID, music.ItemStateUpgradable, 1); err != nil {
		t.Fatalf("SetAlbumState: %v", err)
	}
	searcher := &fakeIndexerSearcher{responses: func(indexer.SearchRequest) ([]indexer.RawItem, error) {
		return []indexer.RawItem{
			rawItem("guid-flac", "Nosi Zada-Devokavur-2001-FLAC-GROUP"),
			rawItem("guid-repack", "Nosi Zada-Devokavur-REPACK-2001-MP3-320-GROUP"),
		}, nil
	}}
	outcomes := func(ctx context.Context) map[string]string {
		result, err := env.search().SearchItem(ctx, item.ID, []music.IndexerConn{{ID: 1, Impl: "newznab", Client: searcher}}, env.clock.Now())
		if err != nil {
			t.Fatalf("SearchItem: %v", err)
		}
		got := map[string]string{}
		for _, decision := range result.Decisions {
			got[decision.ReleaseCandidate.GUID] = decision.Decision.Outcome
		}
		return got
	}
	if got, want := outcomes(t.Context()), map[string]string{"guid-flac": "REJECT", "guid-repack": "ACCEPT"}; !reflect.DeepEqual(got, want) {
		t.Errorf("automatic = %v, want %v", got, want)
	}
	if got, want := outcomes(judge.AskedFor(t.Context())), map[string]string{"guid-flac": "ACCEPT", "guid-repack": "ACCEPT"}; !reflect.DeepEqual(got, want) {
		t.Errorf("asked for = %v, want %v", got, want)
	}
}
