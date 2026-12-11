package library_test

import (
	"context"
	"database/sql"
	"maps"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// waitingVideo is a video at relPath of root, queued for review unless queued is false.
func waitingVideo(t *testing.T, opened *store.Store, root int64, relPath string, size int64, queued bool) library.UnmeasuredFile {
	t.Helper()
	object := readBack(t, opened, librarydb.CreateMediaObjectParams{
		SizeBytes: size, QuickHash: "q-" + relPath, FirstSeenAt: 1, Kind: sql.NullString{String: "video", Valid: true},
	})
	write(t, opened, func(ctx context.Context, q *librarydb.Queries) error {
		_, err := q.AddLibraryPath(ctx, librarydb.AddLibraryPathParams{
			MediaObjectID: object.ID, RootFolderID: root, RelPath: relPath, LinkKind: "primary", IsPrimary: 1, CreatedAt: 1,
		})
		return err
	})
	if queued {
		entry := library.QueueEntry{MediaObjectID: object.ID, RootFolderID: root, RelPath: relPath, At: 100}
		// Seen twice with the same answer, the file's automatic retry moves a day out.
		for range 2 {
			if err := library.NewUnidentified(opened).Record(t.Context(), []library.QueueEntry{entry}); err != nil {
				t.Fatal(err)
			}
		}
	}
	return library.UnmeasuredFile{MediaObjectID: object.ID, SizeBytes: size, RootFolderID: root, RelPath: relPath}
}

func listWithoutStashPhash(t *testing.T, physical library.Physical, roots ...int64) []library.UnmeasuredFile {
	t.Helper()
	files, err := physical.ListUnplacedVideoWithoutStashPhash(t.Context(), roots, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// Only waiting videos of the asked roots are hashed, once per size, a failure included; a hash makes the file due.
func TestStashPhashIsTakenOncePerSizeOfAWaitingVideo(t *testing.T) {
	opened, _ := newLibrary(t)
	physical := library.NewPhysical(opened)
	first := waitingVideo(t, opened, 1, "Studio/a.mp4", 1000, true)
	second := waitingVideo(t, opened, 1, "Studio/b.mp4", 2000, true)
	waitingVideo(t, opened, 2, "Other/c.mp4", 3000, true)
	waitingVideo(t, opened, 1, "Studio/placed.mp4", 4000, false)

	if got := listWithoutStashPhash(t, physical, 1); len(got) != 2 || got[0] != first || got[1] != second {
		t.Fatalf("listed = %+v, want the two waiting videos of root 1", got)
	}
	if got := listWithoutStashPhash(t, physical); len(got) != 0 {
		t.Errorf("no roots listed %+v", got)
	}
	at := time.Unix(500, 0)
	if err := physical.RecordStashPhash(t.Context(), first, 0xfedcba9876543210, true, at); err != nil {
		t.Fatal(err)
	}
	if err := physical.RecordStashPhash(t.Context(), second, 0, false, at); err != nil {
		t.Fatal(err)
	}
	if got := listWithoutStashPhash(t, physical, 1); len(got) != 0 {
		t.Errorf("listed again = %+v, want both attempts remembered", got)
	}
	if count, err := physical.CountUnplacedVideoWithoutStashPhash(t.Context(), []int64{1, 2}); err != nil || count != 1 {
		t.Errorf("count = %d, %v; want the one of root 2", count, err)
	}
	unidentified := library.NewUnidentified(opened)
	if row, err := unidentified.Get(t.Context(), first.MediaObjectID); err != nil || row.NextTryAt != 0 {
		t.Errorf("hashed file next try = %d, %v; want due now", row.NextTryAt, err)
	}
	if row, err := unidentified.Get(t.Context(), second.MediaObjectID); err != nil || row.NextTryAt == 0 {
		t.Errorf("failed file next try = %d, %v; want its retry left where it was", row.NextTryAt, err)
	}

	phashes, err := physical.StashPhashesAt(t.Context(), 1, []string{"Studio/a.mp4", "Studio/b.mp4", "Studio/placed.mp4"})
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]uint64{"Studio/a.mp4": 0xfedcba9876543210}; !maps.Equal(phashes, want) {
		t.Errorf("phashes = %v, want %v", phashes, want)
	}

	// Other bytes at the same path: the old hash no longer stands for the file, which is hashed again.
	write(t, opened, func(ctx context.Context, q *librarydb.Queries) error {
		return q.SetMediaObjectContent(ctx, librarydb.SetMediaObjectContentParams{SizeBytes: 1500, QuickHash: "q-new", ID: first.MediaObjectID})
	})
	first.SizeBytes = 1500
	if got := listWithoutStashPhash(t, physical, 1); len(got) != 1 || got[0] != first {
		t.Errorf("listed = %+v, want the changed file", got)
	}
	if phashes, err := physical.StashPhashesAt(t.Context(), 1, []string{"Studio/a.mp4"}); err != nil || len(phashes) != 0 {
		t.Errorf("phashes of the changed file = %v, %v; want none", phashes, err)
	}
}
