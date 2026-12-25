package probe_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/nodes"
	"github.com/makearr/Solarr/internal/nodes/delegate"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/mediatool"
	"github.com/makearr/Solarr/internal/scanning/probe"
)

// binaries answers ffprobe and fpcalc for any file and fails ffmpeg, so a video's hash is a recorded failed attempt.
type binaries struct{}

func (binaries) Lookup(string) error { return nil }

func (b binaries) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	return b.RunInput(ctx, nil, name, args...)
}

func (binaries) RunInput(_ context.Context, _ []byte, name string, args ...string) ([]byte, error) {
	file := args[len(args)-1]
	switch {
	case name == "fpcalc":
		return []byte(`{"duration":3,"fingerprint":[7,8,9]}`), nil
	case name != "ffprobe":
		return nil, errors.New("no decoder here")
	case strings.HasSuffix(file, ".mkv"):
		return []byte(`{"format":{"format_name":"matroska","duration":"60","bit_rate":"900000"},"streams":[{"codec_type":"video","codec_name":"hevc","width":1920,"height":1080},{"codec_type":"audio","codec_name":"aac","channels":2,"sample_rate":"48000"}]}`), nil
	default:
		return []byte(`{"format":{"format_name":"flac","duration":"3","bit_rate":"705600"},"streams":[{"codec_type":"audio","codec_name":"flac","channels":2,"sample_rate":"44100","bits_per_raw_sample":"16"}]}`), nil
	}
}

type counted struct {
	mu    sync.Mutex
	kinds []nodes.Kind
}

func (c *counted) Run(ctx context.Context, errand nodes.Errand) error {
	c.mu.Lock()
	c.kinds = append(c.kinds, errand.Kind)
	c.mu.Unlock()
	return errand.Run(ctx)
}

// rows is every row of every table, so two libraries can be compared whole.
func rows(t *testing.T, opened *store.Store) map[string][]string {
	t.Helper()
	query := func(statement string) []string {
		result, err := opened.Read().QueryContext(t.Context(), statement)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = result.Close() }()
		columns, err := result.Columns()
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for result.Next() {
			values, targets := make([]any, len(columns)), make([]any, len(columns))
			for index := range values {
				targets[index] = &values[index]
			}
			if err := result.Scan(targets...); err != nil {
				t.Fatal(err)
			}
			out = append(out, fmt.Sprint(values...))
		}
		if err := result.Err(); err != nil {
			t.Fatal(err)
		}
		slices.Sort(out)
		return out
	}
	tables := map[string][]string{}
	// The migration table carries the time the database was made.
	for _, name := range query("SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE '%migration%' AND name NOT LIKE '%goose%'") {
		name = strings.Trim(name, "[]")
		tables[name] = query("SELECT * FROM " + name)
	}
	return tables
}

// G5: with only the built-in node the sweep leaves the same rows as the tool called directly.
func TestJob_RunThroughTheBrokerLeavesTheSameRows(t *testing.T) {
	root := t.TempDir()
	names := []string{"film.mkv", "song.flac", "tune.flac"}
	for index, name := range names {
		content := make([]byte, 200<<10)
		content[0] = byte(index + 1)
		if err := os.WriteFile(filepath.Join(root, name), content, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	node := &counted{}
	broker := nodes.NewBroker(func() []nodes.NodeState {
		on := map[nodes.Group]bool{}
		for _, group := range nodes.Groups {
			on[group] = true
		}
		return []nodes.NodeState{{ID: 1, Builtin: true, Online: true, Enabled: true, Groups: on}}
	}, func(int64) nodes.Runner { return node })
	seam := delegate.Seam{
		Broker: func() *nodes.Broker { return broker },
		Roots:  func() map[int64]string { return map[int64]string{1: root} },
	}
	oshash := func(_ context.Context, name string) (string, error) {
		return library.OSHash(fsx.NewOS(), name, 200<<10)
	}

	sweep := func(tool mediatool.Tool, hash func(context.Context, string) (string, error)) map[string][]string {
		opened := newLibrary(t)
		physical := library.NewPhysical(opened)
		files := make([]library.PhysicalFile, len(names))
		for index, name := range names {
			files[index] = library.PhysicalFile{RelPath: name, SizeBytes: 200 << 10, QuickHash: name, FirstSeenAt: time.Unix(0, 0)}
		}
		if _, err := physical.RegisterBatch(t.Context(), 1, files); err != nil {
			t.Fatal(err)
		}
		job := probe.NewJob(probe.Config{
			Physical: physical, Coverage: library.NewProbeCoverage(opened, clock.NewFakeAtEpoch()),
			Roots: fakeRoots{1: settings.RootFolder{ID: 1, Path: root, Online: true}}, Tool: tool, OSHash: hash,
			FS: fsx.NewOS(), Clock: clock.NewFakeAtEpoch(), Logger: slog.New(slog.DiscardHandler),
		})
		if err := job.Run(t.Context(), jobs.Job{}); err != nil {
			t.Fatalf("Run: %v", err)
		}
		return rows(t, opened)
	}

	direct := sweep(mediatool.New(binaries{}, 2), nil)
	if len(node.kinds) != 0 {
		t.Fatalf("the direct sweep made errands: %v", node.kinds)
	}
	delegated := sweep(seam.Tool(mediatool.New(binaries{}, 2)), seam.OSHash(oshash))
	for _, kind := range []nodes.Kind{nodes.KindTagsRead, nodes.KindFileHash, nodes.KindStashPhash, nodes.KindAcousticPrint} {
		if !slices.Contains(node.kinds, kind) {
			t.Errorf("the delegated sweep made no %s errand: %v", kind, node.kinds)
		}
	}
	for table, want := range direct {
		if got := delegated[table]; !reflect.DeepEqual(got, want) {
			t.Errorf("%s:\n through the broker %v\n direct             %v", table, got, want)
		}
	}
	if len(direct["media_object_fingerprint"]) == 0 {
		t.Error("the fixture left no fingerprint to compare")
	}
}
