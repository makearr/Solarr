package music_test

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/storetest"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/metadata/metacache"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/migrations"
)

func newResolveFixture(t *testing.T, source musicbrainz.Source) (
	*store.Store, library.Identity, library.Unidentified, musicbrainz.Provider, *clock.Fake,
) {
	t.Helper()
	directory := t.TempDir()
	backups := filepath.Join(directory, "backups")
	if err := os.MkdirAll(backups, 0o755); err != nil {
		t.Fatalf("create backup directory: %v", err)
	}
	fake := clock.NewFakeAtEpoch()

	libraryStore, err := storetest.Open(t, fake, store.Config{
		Name: "library", Path: filepath.Join(directory, "library.db"), Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("Open library: %v", err)
	}
	t.Cleanup(func() { _ = libraryStore.Close() })
	libraryOwner, err := migrations.Library()
	if err != nil {
		t.Fatalf("migrations.Library: %v", err)
	}
	if err := store.Migrate(t.Context(), libraryStore, backups, libraryOwner); err != nil {
		t.Fatalf("Migrate library: %v", err)
	}

	metadataStore, err := storetest.Open(t, fake, store.Config{
		Name: "metadata", Path: filepath.Join(directory, "metadata.db"), Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("Open metadata: %v", err)
	}
	t.Cleanup(func() { _ = metadataStore.Close() })
	metadataOwner, err := migrations.Metadata()
	if err != nil {
		t.Fatalf("migrations.Metadata: %v", err)
	}
	if err := store.Migrate(t.Context(), metadataStore, backups, metadataOwner); err != nil {
		t.Fatalf("Migrate metadata: %v", err)
	}

	provider := musicbrainz.New(musicbrainz.Config{
		Sources: []musicbrainz.Source{source}, Cache: metacache.New(metadataStore),
		Clock: fake, Logger: slog.New(slog.DiscardHandler),
	})
	return libraryStore, library.NewIdentity(libraryStore), library.NewUnidentified(libraryStore), provider, fake
}

// queueEntry registers a real media_object first (identification_queue's own
// foreign key requires one to already exist -- the same order
// music.Consumer's own scan-time write already follows) and returns its id.
func queueEntry(t *testing.T, opened *store.Store, unidentified library.Unidentified, rootFolderID int64, relPath, quickHash string) int64 {
	t.Helper()
	ids, err := library.NewPhysical(opened).RegisterBatch(t.Context(), rootFolderID, []library.PhysicalFile{
		{RelPath: relPath, SizeBytes: 1, QuickHash: quickHash, FirstSeenAt: firstSeen},
	})
	if err != nil {
		t.Fatalf("RegisterBatch: %v", err)
	}
	mediaObjectID := ids[0].MediaObjectID

	err = unidentified.Record(t.Context(), []library.QueueEntry{{
		MediaObjectID: mediaObjectID, RootFolderID: rootFolderID, RelPath: relPath,
		Candidates: []model.Identification{{
			Strategy: "parse", Confidence: 0.4,
			ExternalID: &model.ExternalID{Provider: music.ProviderReleaseGroup, ExternalID: "rg-1", Confidence: 0.4},
		}},
		At: firstSeen.Unix(),
	}})
	if err != nil {
		t.Fatalf("Record: %v", err)
	}
	return mediaObjectID
}

func TestResolveUnidentified_CreatesTheWorkLinksTheRootFolderAndClearsTheQueue(t *testing.T) {
	source := &fakeSource{rg: musicbrainz.ReleaseGroup{MBID: "rg-1", Title: "Zuroveguv Wants to Dance"}}
	opened, identity, unidentified, provider, fake := newResolveFixture(t, source)
	mediaObjectID := queueEntry(t, opened, unidentified, 7, "Artist/Album/01.flac", "h1")

	workID, err := music.ResolveUnidentified(t.Context(), fake, provider, identity, unidentified,
		mediaObjectID, music.ProviderReleaseGroup, "rg-1")
	if err != nil {
		t.Fatalf("ResolveUnidentified: %v", err)
	}
	if workID == 0 {
		t.Fatal("workID = 0, want a real id")
	}
	if manual, err := unidentified.ManuallyIdentified(t.Context(), []int64{mediaObjectID}); err != nil || !manual[mediaObjectID] {
		t.Errorf("ManuallyIdentified = %v, %v; want the resolved file remembered as a person's choice", manual, err)
	}

	work := library.NewWorks(opened)
	detail, err := work.Detail(t.Context(), workID)
	if err != nil {
		t.Fatalf("Detail: %v", err)
	}
	if detail.Work.CanonicalTitle != "Zuroveguv Wants to Dance" {
		t.Errorf("CanonicalTitle = %q, want the real MusicBrainz title", detail.Work.CanonicalTitle)
	}
	if len(detail.RootFolderIDs) != 1 || detail.RootFolderIDs[0] != 7 {
		t.Errorf("RootFolderIDs = %v, want [7] -- the queued file's own root folder", detail.RootFolderIDs)
	}

	if _, err := unidentified.Get(t.Context(), mediaObjectID); err == nil {
		t.Error("queue entry still present after a successful resolve")
	}
}

// MusicBrainz answers a merged album's old id with the album it became: that is the id the library keeps.
func TestResolveUnidentified_AMergedAlbumIsKeptUnderItsCurrentID(t *testing.T) {
	source := &fakeSource{rg: musicbrainz.ReleaseGroup{MBID: "rg-current", Title: "Zuroveguv Wants to Dance"}}
	opened, identity, unidentified, provider, fake := newResolveFixture(t, source)
	mediaObjectID := queueEntry(t, opened, unidentified, 7, "Artist/Album/01.flac", "h1")
	workID, err := music.ResolveUnidentified(t.Context(), fake, provider, identity, unidentified, mediaObjectID, music.ProviderReleaseGroup, "rg-old")
	if err != nil {
		t.Fatalf("ResolveUnidentified: %v", err)
	}
	detail, err := library.NewWorks(opened).Detail(t.Context(), workID)
	if err != nil || len(detail.ExternalIDs) != 1 || detail.ExternalIDs[0].ExternalID != "rg-current" {
		t.Errorf("ids = %+v, %v; want the current id alone", detail.ExternalIDs, err)
	}
}

// Resolving the same candidate twice (a double click, or a retry after a
// network blip left the client unsure) must not create a second work --
// ResolveWorks' own find-or-create idempotency already guarantees this, this
// test is what proves the manual-resolve path does not defeat it.
func TestResolveUnidentified_IsIdempotentOnTheSameExternalID(t *testing.T) {
	source := &fakeSource{rg: musicbrainz.ReleaseGroup{MBID: "rg-1", Title: "Zuroveguv Wants to Dance"}}
	opened, identity, unidentified, provider, fake := newResolveFixture(t, source)
	firstID := queueEntry(t, opened, unidentified, 7, "Artist/Album/01.flac", "h1")
	secondID := queueEntry(t, opened, unidentified, 7, "Artist/Album/02.flac", "h2")

	first, err := music.ResolveUnidentified(t.Context(), fake, provider, identity, unidentified,
		firstID, music.ProviderReleaseGroup, "rg-1")
	if err != nil {
		t.Fatalf("ResolveUnidentified (first): %v", err)
	}
	second, err := music.ResolveUnidentified(t.Context(), fake, provider, identity, unidentified,
		secondID, music.ProviderReleaseGroup, "rg-1")
	if err != nil {
		t.Fatalf("ResolveUnidentified (second): %v", err)
	}
	if first != second {
		t.Errorf("work ids = %d and %d, want the same work for the same external id", first, second)
	}
}

func TestResolveUnidentified_UnsupportedProviderIsRefused(t *testing.T) {
	source := &fakeSource{}
	opened, identity, unidentified, provider, fake := newResolveFixture(t, source)
	mediaObjectID := queueEntry(t, opened, unidentified, 7, "Artist/Album/01.flac", "h1")

	_, err := music.ResolveUnidentified(t.Context(), fake, provider, identity, unidentified,
		mediaObjectID, "some-other-provider", "x")
	if !errors.Is(err, music.ErrUnsupportedProvider) {
		t.Errorf("err = %v, want ErrUnsupportedProvider", err)
	}
}

func TestResolveUnidentified_MusicBrainzFailureLeavesTheQueueEntryInPlace(t *testing.T) {
	source := &fakeSource{err: errors.New("musicbrainz unavailable")}
	opened, identity, unidentified, provider, fake := newResolveFixture(t, source)
	mediaObjectID := queueEntry(t, opened, unidentified, 7, "Artist/Album/01.flac", "h1")

	if _, err := music.ResolveUnidentified(t.Context(), fake, provider, identity, unidentified,
		mediaObjectID, music.ProviderReleaseGroup, "rg-1"); err == nil {
		t.Fatal("want an error when the provider fails")
	}
	if _, err := unidentified.Get(t.Context(), mediaObjectID); err != nil {
		t.Errorf("Get: %v, want the queue entry still present after a failed resolve", err)
	}
}
