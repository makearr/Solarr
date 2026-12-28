// Package nodeagent is the worker node: it registers with its instances, finds their folders, asks for errands, runs
// them with the same runner the instance uses, and reports.
package nodeagent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"path"
	"sync"
	"time"

	"github.com/makearr/Solarr/internal/api/apiclient/gen"
	"github.com/makearr/Solarr/internal/nodes"
	"github.com/makearr/Solarr/internal/nodes/runner"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/instancelink"
	"github.com/makearr/Solarr/internal/platform/pathmatch"
	"github.com/makearr/Solarr/internal/scanning/watch"
)

// Calls is one instance as the node talks to it; instancelink.Node implements it.
type Calls interface {
	Register(ctx context.Context, body gen.NodeRegistration) (gen.NodeRegistered, error)
	Roots(ctx context.Context) ([]gen.NodeRoot, error)
	ReportPaths(ctx context.Context, body gen.NodeFindings) error
	Poll(ctx context.Context, body gen.NodePoll) (gen.NodeOrders, error)
	Changes(ctx context.Context, body gen.NodeChanges) error
	Progress(ctx context.Context, token string, done, total int64) error
	Part(ctx context.Context, token string, body gen.NodePart) error
	Result(ctx context.Context, token string, body gen.NodeResult) error
	Fetch(ctx context.Context, token, name string, from int64) (instancelink.Incoming, error)
	Send(ctx context.Context, token, name string, ref nodes.Ref, body io.Reader) error
}

// Master is one instance this node works for.
type Master struct {
	// Name is how the log calls it: its address.
	Name  string
	Calls Calls
}

// Encoder is one encoder that works on the node's machine.
type Encoder struct {
	Engine, Codec string
	TenBit        bool
}

// Config is what the node is made of.
type Config struct {
	ID, Name, Version string
	// TempDir holds the health file and, below solarr-node, everything that is wiped at start.
	TempDir string
	// MaxParallel caps what runs at once across all masters; zero is no cap of its own.
	MaxParallel int
	Encoders    []Encoder
	// Cores and EncodeEngines are what the instance sets the node's conversion limits by.
	Cores, EncodeEngines int
	Tools                map[string]string
	// ExtraPaths are folders to look for the libraries in beside the mounts.
	ExtraPaths []string
	Masters    []Master

	FS     fsx.FS
	Clock  clock.Clock
	Logger *slog.Logger
	// Deps builds what a call runs with here.
	Deps func(mapping nodes.Mapping, writable func(root int64) bool) runner.Deps
	// Resolve follows symlinks, so a ref cannot leave its root through one.
	Resolve func(name string) (string, error)
	// Hash is the quick hash, the same as the instance's.
	Hash pathmatch.Hasher
	// BinDir is the recycle bin folder writing is tried in.
	BinDir string
	// FreeBytes is the room left below a folder.
	FreeBytes func(dir string) (int64, error)
	// Watcher starts an inotify instance; nil watches nothing.
	Watcher func() (watch.Notifier, error)
}

// Agent runs a node.
type Agent struct {
	config Config
	logger *slog.Logger
	slots  chan struct{}

	mu sync.Mutex
	// busy counts the errands taking a slot, across masters.
	busy int
}

// New builds an agent.
func New(config Config) *Agent {
	agent := &Agent{config: config, logger: config.Logger}
	if config.MaxParallel > 0 {
		agent.slots = make(chan struct{}, config.MaxParallel)
	}
	return agent
}

const (
	// healthFile is touched after every poll that was answered.
	healthFile = "health"
	// workFolder below TempDir is the only thing the node ever wipes.
	workFolder = "solarr-node"
	// shutdownGrace is how long running work has to finish when the node stops.
	shutdownGrace = 10 * time.Second
)

// HealthPath is the file a healthcheck reads the age of.
func HealthPath(tempDir string) string { return path.Join(tempDir, healthFile) }

// Run works until ctx ends. One instance being away does not stop the work for another.
func (a *Agent) Run(ctx context.Context) error {
	work := path.Join(a.config.TempDir, workFolder)
	if err := removeAll(a.config.FS, work); err != nil {
		return fmt.Errorf("nodeagent: clear %s: %w", work, err)
	}
	if err := a.config.FS.MkdirAll(work, 0o755); err != nil {
		return fmt.Errorf("nodeagent: %w", err)
	}
	var wait sync.WaitGroup
	for index, one := range a.config.Masters {
		wait.Add(1)
		m := newMaster(a, one, path.Join(work, fmt.Sprint(index)))
		go func() {
			defer wait.Done()
			m.serve(ctx)
		}()
	}
	wait.Wait()
	return nil
}

// free is the room left under the node's cap.
func (a *Agent) free() *int {
	if a.slots == nil {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	free := max(0, a.config.MaxParallel-a.busy)
	return &free
}

// takeSlot waits for room under the cap; a sweep takes none, since the reads it waits for must run beside it.
func (a *Agent) takeSlot(ctx context.Context, kind nodes.Kind) (release func(), err error) {
	if a.slots == nil || kind == nodes.KindScanSweep {
		return func() {}, nil
	}
	a.count(1)
	select {
	case a.slots <- struct{}{}:
		return func() { a.count(-1); <-a.slots }, nil
	case <-ctx.Done():
		a.count(-1)
		return nil, ctx.Err()
	}
}

func (a *Agent) count(change int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.busy += change
}

func (a *Agent) touchHealth() {
	file, err := a.config.FS.Create(HealthPath(a.config.TempDir))
	if err == nil {
		err = file.Close()
	}
	if err != nil {
		a.logger.Warn("health file not written", "error", err)
	}
}

// removeAll deletes a folder of the node's own with everything in it; a missing one is fine.
func removeAll(fsys fsx.FS, dir string) error {
	entries, err := fsys.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		child := path.Join(dir, entry.Name)
		if entry.IsDir {
			if err := removeAll(fsys, child); err != nil {
				return err
			}
			continue
		}
		if err := fsys.Remove(child); err != nil {
			return err
		}
	}
	return fsys.Remove(dir)
}
