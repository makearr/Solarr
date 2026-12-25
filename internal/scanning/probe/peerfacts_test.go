package probe_test

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/mediatool"
	"github.com/makearr/Solarr/internal/platform/previewstore"
	"github.com/makearr/Solarr/internal/scanning/probe"
)

type knowingPeers map[int64]probe.Facts

func (k knowingPeers) Facts(_ context.Context, ids []int64, _ probe.Wanted) map[int64]probe.Facts {
	answer := map[int64]probe.Facts{}
	for _, id := range ids {
		if facts, found := k[id]; found {
			answer[id] = facts
		}
	}
	return answer
}

// What a peer already computed is recorded instead of read from the file; a part it does not know is made here.
func TestJob_RunTakesWhatAPeerKnows(t *testing.T) {
	opened := newLibrary(t)
	physical := library.NewPhysical(opened)
	root, previews := t.TempDir(), t.TempDir()
	for _, name := range []string{"known.mkv", "partly.mkv"} {
		if err := os.WriteFile(filepath.Join(root, name), make([]byte, 100), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ids, err := physical.RegisterBatch(t.Context(), 1, []library.PhysicalFile{
		{RelPath: "known.mkv", SizeBytes: 100, QuickHash: "a", FirstSeenAt: time.Unix(0, 0)},
		{RelPath: "partly.mkv", SizeBytes: 100, QuickHash: "b", FirstSeenAt: time.Unix(0, 0)},
	})
	if err != nil {
		t.Fatal(err)
	}
	phash := uint64(1<<63 + 9)
	job := probe.NewJob(probe.Config{
		Physical:      physical,
		Coverage:      library.NewProbeCoverage(opened, clock.NewFakeAtEpoch()),
		Roots:         fakeRoots{1: settings.RootFolder{ID: 1, Path: root, Online: true}},
		Tool:          &previewingTool{hashingTool{fakeTool: fakeTool{measured: mediatool.Measured{FormatName: "matroska", Duration: time.Second}}}},
		FS:            fsx.NewOS(),
		VideoPreviews: func() bool { return true },
		PreviewsDir:   previews,
		Peers: knowingPeers{
			ids[0].MediaObjectID: {StashPhash: &phash, Preview: mediatool.Preview{Frame: []byte("peer frame"), Sheet: []byte("peer sheet")}},
			ids[1].MediaObjectID: {StashPhash: &phash},
		},
		Clock:  clock.NewFakeAtEpoch(),
		Logger: slog.New(slog.DiscardHandler),
	})
	if err := job.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	for index, want := range []string{"peer frame", "frame:partly.mkv"} {
		got, err := os.ReadFile(previewstore.Path(previews, ids[index].MediaObjectID, previewstore.Frame, ".webp"))
		if err != nil || string(got) != want {
			t.Errorf("frame %d = %q, %v; want %q", index, got, err, want)
		}
	}
	phashes, err := physical.StashPhashesAt(t.Context(), 1, []string{"known.mkv", "partly.mkv"})
	if err != nil || phashes["known.mkv"] != phash || phashes["partly.mkv"] != phash {
		t.Errorf("phashes = %v, %v; want the peer's for both", phashes, err)
	}
}
