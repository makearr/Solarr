package probe_test

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/nodes"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/mediatool"
	"github.com/makearr/Solarr/internal/scanning/probe"
)

// unreachedTool is fakeTool whose errands find no node: all of them, or only the hashes and fingerprints.
type unreachedTool struct {
	fakeTool
	tags bool
}

func (u *unreachedTool) ReadTags(ctx context.Context, paths []string) ([]mediatool.Probe, error) {
	if u.tags {
		return nil, nodes.ErrNoRunner
	}
	return u.fakeTool.ReadTags(ctx, paths)
}

func (*unreachedTool) StashPhash(context.Context, string) (uint64, error) {
	return 0, nodes.ErrNoRunner
}

func (*unreachedTool) AudioFingerprint(context.Context, string) (mediatool.AudioFingerprint, error) {
	return mediatool.AudioFingerprint{}, nodes.ErrNoRunner
}

func TestJob_RunRecordsNothingAboutAFileNoNodeRead(t *testing.T) {
	for _, tags := range []bool{true, false} {
		opened := newLibrary(t)
		physical := library.NewPhysical(opened)
		root := t.TempDir()
		var files []library.PhysicalFile
		for _, name := range []string{"film.mkv", "song.flac"} {
			if err := os.WriteFile(filepath.Join(root, name), make([]byte, 100), 0o644); err != nil {
				t.Fatal(err)
			}
			files = append(files, library.PhysicalFile{RelPath: name, SizeBytes: 100, QuickHash: name, FirstSeenAt: time.Unix(0, 0)})
		}
		if _, err := physical.RegisterBatch(t.Context(), 1, files); err != nil {
			t.Fatal(err)
		}
		job := probe.NewJob(probe.Config{
			Physical: physical, Coverage: library.NewProbeCoverage(opened, clock.NewFakeAtEpoch()),
			Roots: fakeRoots{1: settings.RootFolder{ID: 1, Path: root, Online: true}},
			Tool:  &unreachedTool{fakeTool: fakeTool{measured: mediatool.Measured{FormatName: "matroska", Duration: time.Second}}, tags: tags},
			FS:    fsx.NewOS(), Clock: clock.NewFakeAtEpoch(), Logger: slog.New(slog.DiscardHandler),
		})
		err := job.Run(t.Context(), jobs.Job{})
		if tags {
			// The run is asked again, and no file is remembered as unreadable.
			if !errors.Is(err, nodes.ErrNoRunner) {
				t.Errorf("Run = %v, want the sweep to stop for want of a node", err)
			}
			if failed, err := physical.CountProbeFailures(t.Context()); err != nil || failed != 0 {
				t.Errorf("probe failures = %d, %v; want none", failed, err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if videos, err := physical.ListVideoWithoutHashOrPreview(t.Context(), 0, 10, false); err != nil || len(videos) != 1 {
			t.Errorf("videos still to hash = %+v, %v; want the film", videos, err)
		}
		if audio, err := physical.ListAudioWithoutFingerprint(t.Context(), 0, 10); err != nil || len(audio) != 1 {
			t.Errorf("files still to fingerprint = %+v, %v; want the song", audio, err)
		}
	}
}
