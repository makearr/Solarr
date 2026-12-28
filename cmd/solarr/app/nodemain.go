package app

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/moving/mover"
	"github.com/makearr/Solarr/internal/nodes"
	"github.com/makearr/Solarr/internal/nodes/nodeagent"
	"github.com/makearr/Solarr/internal/nodes/runner"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/config"
	"github.com/makearr/Solarr/internal/platform/fswatch"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/instancelink"
	"github.com/makearr/Solarr/internal/platform/mediatool"
	"github.com/makearr/Solarr/internal/platform/privilege"
	"github.com/makearr/Solarr/internal/platform/secrets"
	"github.com/makearr/Solarr/internal/platform/transcode"
	"github.com/makearr/Solarr/internal/scanning/scan"
	"github.com/makearr/Solarr/internal/scanning/watch"
	"github.com/makearr/Solarr/internal/service/subtitles"
	"github.com/makearr/Solarr/internal/service/transcoder"
)

// NodeTempDir is where a node keeps its files unless told otherwise: beside its configuration.
func NodeTempDir(configPath string) string { return filepath.Join(filepath.Dir(configPath), "cache") }

// serveNode runs a worker node: no database, no web interface, no providers and no listening port.
func serveNode(ctx context.Context, configPath string, out io.Writer, build Build) error {
	fsys := fsx.FS(fsx.NewOS())
	timezone := privilege.ApplyTimezone(os.LookupEnv, out)
	identity, err := privilege.Resolve(os.LookupEnv)
	if err != nil {
		return err
	}
	privilege.WarnIfUnapplicable(identity, out)
	env, err := config.OSEnv(fsys)
	if err != nil {
		return err
	}
	settings, err := config.NodeFrom(env, NodeTempDir(configPath))
	if err != nil {
		return err
	}
	logger, _ := newLogger(config.Config{Logging: settings.Logging})
	logger.Info("starting as a worker node", "version", build.Version, "timezone", timezone)
	if err := fsys.MkdirAll(settings.TempDir, 0o755); err != nil {
		return fmt.Errorf("node: temporary folder: %w", err)
	}
	// Only the node's own folder is handed over; libraries are never chowned.
	if _, err := privilege.Apply(fsys, identity, []string{settings.TempDir}, logger); err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	host, _ := os.Hostname()
	id := nodeID(fsys, filepath.Dir(configPath), cmp.Or(settings.Name, host), logger)
	// Without a name worth showing the instance gives it one.
	name := cmp.Or(settings.Name, readableHost(host))
	agent, err := newNodeAgent(ctx, fsys, logger, settings, build, name, id)
	if err != nil {
		return err
	}
	return agent.Run(ctx)
}

// nodeEncoders are the encoders that work on this machine, as a node reports them.
func nodeEncoders(service *transcode.Service) []nodeagent.Encoder {
	var encoders []nodeagent.Encoder
	for _, row := range service.Encoders() {
		if row.Working {
			encoders = append(encoders, nodeagent.Encoder{Engine: string(row.Engine), Codec: string(row.Codec), TenBit: row.TenBit})
		}
	}
	return encoders
}

// nodeID is what the instance knows this node by, kept beside the configuration so it survives a new container.
func nodeID(fsys fsx.FS, configDir, name string, logger *slog.Logger) string {
	file := filepath.Join(configDir, "node-id")
	if opened, err := fsys.Open(file); err == nil {
		data, readErr := io.ReadAll(io.LimitReader(opened, 128))
		_ = opened.Close()
		if id := strings.TrimSpace(string(data)); readErr == nil && len(id) >= 8 && len(id) <= 64 {
			return id
		}
	}
	var random [16]byte
	// crypto/rand does not fail on the systems Solarr runs on.
	_, _ = rand.Read(random[:])
	id := hex.EncodeToString(random[:])
	err := fsys.MkdirAll(configDir, 0o755)
	if err == nil {
		var created io.WriteCloser
		if created, err = fsys.Create(file); err == nil {
			_, err = io.WriteString(created, id+"\n")
			if closeErr := created.Close(); err == nil {
				err = closeErr
			}
		}
	}
	if err != nil {
		// Without a place to keep it the name has to do, so a restart is not a new node.
		logger.Warn("the node's id cannot be kept; it is taken from its name", "error", err)
		sum := sha256.Sum256([]byte(name))
		return hex.EncodeToString(sum[:16])
	}
	return id
}

func newNodeAgent(ctx context.Context, fsys fsx.FS, logger *slog.Logger, settings config.Node, build Build, name, id string) (*nodeagent.Agent, error) {
	cl := clock.NewSystem()
	limiter, breaker := nodeBudget(cl)
	var masters []nodeagent.Master
	for _, one := range settings.Masters {
		link, err := instancelink.NewNode(instancelink.Config{
			BaseURL: one.URL, Key: secrets.Secret(one.Key), UserAgent: "Solarr node " + build.Version, Clock: cl,
			Limiter: limiter, Breaker: breaker,
		})
		if err != nil {
			return nil, err
		}
		masters = append(masters, nodeagent.Master{Name: one.URL, Calls: link})
	}

	converter := transcode.NewService(mediatool.ExecRunner{}, transcode.ExecPiper{Dir: filepath.Join(settings.TempDir, "transcode"), IONice: mediatool.IONice{Class: 2}}, fsys)
	converter.Detect(ctx)
	converter.DetectEncoders(ctx)
	tool := mediatool.New(nil, 0)
	pipeline := &transcoder.Service{
		Hardware: converter, Devices: converter.DeviceFor, Prober: converter, Tagger: transcodeTagger{tool: tool},
		Starter: transcode.ExecStarter{Nice: mediatool.Nice{Level: 19}, IONice: mediatool.IONice{Class: 3}, Clock: cl},
		// The instance decides how many run; here nothing waits for a lane.
		Slots: transcoder.NewSlots(func(bool) map[transcoder.Lane]int {
			return map[transcoder.Lane]int{transcoder.LaneCPU: 64, transcoder.LaneGPU: 64, transcoder.LaneAudio: 64, transcoder.LaneBooks: 64}
		}, func() int { return 0 }, cl),
		FS: fsys, Clock: cl, Logger: logger, ScratchDir: filepath.Join(settings.TempDir, "scratch"),
	}

	return nodeagent.New(nodeagent.Config{
		ID: id, Name: name, Version: build.Version, TempDir: settings.TempDir, MaxParallel: settings.MaxParallel,
		Encoders: nodeEncoders(converter), Cores: converter.CPUCores(), EncodeEngines: converter.EncodeEngines(), Tools: toolVersions(ctx, mediatool.ExecRunner{}), ExtraPaths: settings.ExtraPaths,
		Masters: masters, FS: fsys, Clock: cl, Logger: logger,
		Deps:    nodeDeps(fsys, cl, tool, pipeline),
		Resolve: fsx.NewOS().Resolve,
		Hash:    library.QuickHash,
		BinDir:  library.RecycleBinDirectory,
		FreeBytes: func(dir string) (int64, error) {
			_, free, err := fsx.NewOS().DiskUsage(dir)
			return free, err
		},
		Watcher: func() (watch.Notifier, error) { return fswatch.New() },
	}), nil
}

// nodeDeps is what a call runs with on a node: the same pieces the instance uses, on this machine's tools.
func nodeDeps(fsys fsx.FS, cl clock.Clock, tool runner.Tool, pipeline *transcoder.Service) func(nodes.Mapping, func(int64) bool) runner.Deps {
	sweeper := scan.NewSweeper(fsys, cl)
	syncer := subtitles.AudioSyncer{Runner: mediatool.ExecRunner{IONice: mediatool.IONice{Class: 3}}}
	return func(mapping nodes.Mapping, writable func(int64) bool) runner.Deps {
		return runner.Deps{
			Mapping: mapping, Tool: tool, Syncer: syncer, Walker: sweeper, Writable: writable,
			Comics: transcodeComics{fsys: fsys}, Convert: pipeline.Convert,
			OSHash: func(_ context.Context, name string) (string, error) {
				info, err := fsys.Stat(name)
				if err != nil {
					return "", err
				}
				return library.OSHash(fsys, name, info.Size)
			},
			Place: func(ctx context.Context, sourcePath, destPath string, sizeBytes int64, ladder []string) (string, error) {
				methods := make([]mover.PlaceMethod, len(ladder))
				for index, method := range ladder {
					methods[index] = mover.PlaceMethod(method)
				}
				used, err := mover.PlaceOne(ctx, fsys, sourcePath, destPath, sizeBytes, methods)
				return string(used), err
			},
		}
	}
}
