package app

import (
	"context"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/moving/mover"
	"github.com/makearr/Solarr/internal/nodes"
	"github.com/makearr/Solarr/internal/nodes/delegate"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// newBroker hands errands to the nodes the settings list; only the built-in one can be reached in this build.
func (p *process) newBroker() *nodes.Broker {
	return nodes.NewBroker(func() []nodes.NodeState { return nodeStates(p.cache.Snapshot().Nodes()) },
		func(int64) nodes.Runner { return nodes.Local{} })
}

func nodeStates(rows []settings.Node) []nodes.NodeState {
	var states []nodes.NodeState
	for _, row := range rows {
		if !row.Builtin {
			continue
		}
		state := nodes.NodeState{
			ID: row.ID, Builtin: true, Online: true, Enabled: row.State == settings.NodeEnabled, Paused: row.Paused,
			Priority: row.Priority, Priorities: map[nodes.Group]int{}, Groups: map[nodes.Group]bool{}, MaxParallel: row.MaxParallel,
		}
		for _, group := range nodes.Groups {
			state.Groups[group] = row.Groups[string(group)]
			if priority, set := row.Priorities[string(group)]; set {
				state.Priorities[group] = priority
			}
		}
		states = append(states, state)
	}
	return states
}

// seam is where jobs hand their file work to the broker.
func (p *process) seam() delegate.Seam {
	return delegate.Seam{
		Sweeping: &p.sweeping,
		Broker:   func() *nodes.Broker { return p.broker },
		Roots: func() map[int64]string {
			folders := p.cache.Snapshot().RootFolders()
			roots := make(map[int64]string, len(folders))
			for _, folder := range folders {
				roots[folder.ID] = folder.Path
			}
			return roots
		},
	}
}

// fileTool is the media tool every job reads and writes library files with.
func (p *process) fileTool() *delegate.Tool { return p.seam().Tool(mediatool.New(nil, 0)) }

// scanningTool is the tool as the scan uses it, so a node's scan group covers the scan's tag reads.
func scanningTool(tool mediatool.Tool) mediatool.Tool {
	if delegated, ok := tool.(*delegate.Tool); ok {
		return delegated.Scanning()
	}
	return tool
}

// localOSHash is how this machine takes a file's OpenSubtitles hash.
func (p *process) localOSHash(_ context.Context, name string) (string, error) {
	info, err := p.fsys.Stat(name)
	if err != nil {
		return "", err
	}
	return library.OSHash(p.fsys, name, info.Size)
}

// localPlace is how this machine copies a file.
func (p *process) localPlace(ctx context.Context, sourcePath, destPath string, sizeBytes int64, ladder []mover.PlaceMethod) (mover.PlaceMethod, error) {
	return mover.PlaceOne(ctx, p.fsys, sourcePath, destPath, sizeBytes, ladder)
}
