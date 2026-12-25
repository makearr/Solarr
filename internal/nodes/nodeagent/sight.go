package nodeagent

import (
	"fmt"
	"path"

	"github.com/makearr/Solarr/internal/nodes"
	"github.com/makearr/Solarr/internal/nodes/runner"
)

// sees says whether the root folders a call reads are still where this machine found them: a share that dropped out looks
// like an empty folder, and its files must not be reported gone or broken. sent are the roots copied over for the call.
func (m *master) sees(call runner.Call, roots map[int64]string, sent map[int64]bool) bool {
	seen := true
	if referring, ok := call.(runner.Referring); ok {
		mapping := nodes.Mapping{Roots: roots, Resolve: m.agent.config.Resolve}
		for _, ref := range referring.Inputs() {
			if sent[ref.Root] {
				continue
			}
			name, err := mapping.Path(ref)
			if err == nil {
				_, err = m.agent.config.FS.Stat(name)
			}
			// One file gone from a folder that still has the others is an answer, not a lost share.
			if err != nil && !m.holdsSamples(ref.Root, roots) {
				seen = false
				break
			}
		}
	}
	if walking, ok := call.(runner.Walking); ok && seen {
		seen = m.holdsSamples(walking.Walks(), roots)
	}
	if !seen {
		m.lost.Store(true)
	}
	return seen
}

// holdsSamples says whether any file the root folder was recognised by is there; a root without samples is believed.
func (m *master) holdsSamples(root int64, roots map[int64]string) bool {
	m.mu.Lock()
	samples := m.samples[root]
	m.mu.Unlock()
	for _, sample := range samples {
		if _, err := m.agent.config.FS.Stat(path.Join(roots[root], sample.RelPath)); err == nil {
			return true
		}
	}
	return len(samples) == 0
}

// lostSight is the error of work whose files went away under it: it is handed on, as if the node had gone.
func lostSight(cause error) error {
	if cause == nil {
		return fmt.Errorf("nodeagent: the folder went away: %w", nodes.ErrLost)
	}
	return fmt.Errorf("nodeagent: the folder went away: %w: %w", nodes.ErrLost, cause)
}
