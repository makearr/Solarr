package app

import (
	"cmp"
	"context"
	"log/slog"
	"path/filepath"
	"strconv"

	"github.com/makearr/Solarr/internal/platform/config"
	"github.com/makearr/Solarr/internal/platform/secrets"
)

// workForPeer is a worker node inside this instance, serving a paired one until ctx ends.
func (p *process) workForPeer(ctx context.Context, peerID int64, baseURL string, key secrets.Secret) {
	logger := p.logger.With(slog.Int64("working_for_peer", peerID))
	dir := filepath.Join(p.config.Paths.CacheDir, "peer-work", strconv.FormatInt(peerID, 10))
	if err := p.fsys.MkdirAll(dir, 0o755); err != nil {
		logger.Warn("cannot work for a paired instance", slog.Any("error", err))
		return
	}
	snapshot := p.cache.Snapshot()
	agent, err := newNodeAgent(ctx, p.fsys, logger, config.Node{
		Masters: []config.NodeMaster{{URL: baseURL, Key: key.Reveal()}}, TempDir: dir,
	}, p.build, cmp.Or(snapshot.InstanceName(), p.defaultName()), snapshot.InstanceID())
	if err != nil {
		logger.Warn("cannot work for a paired instance", slog.Any("error", err))
		return
	}
	if err := agent.Run(ctx); err != nil {
		logger.Warn("stopped working for a paired instance", slog.Any("error", err))
	}
}
