package delegate

import (
	"context"
	"fmt"
	"path"

	"github.com/makearr/Solarr/internal/nodes"
	"github.com/makearr/Solarr/internal/nodes/runner"
	"github.com/makearr/Solarr/internal/scanning/scan"
)

// walker is a library sweep through the broker.
type walker struct {
	seam  Seam
	local scan.Walker
}

// Walker runs local's walks as errands; a folder that is no root folder is walked directly.
func (s Seam) Walker(local scan.Walker) scan.Walker { return walker{seam: s, local: local} }

func rootID(mapping nodes.Mapping, folder string) (int64, bool) {
	var found int64
	for id, root := range mapping.Roots {
		if path.Clean(root) == path.Clean(folder) && (found == 0 || id < found) {
			found = id
		}
	}
	return found, found != 0
}

func (w walker) do(ctx context.Context, broker *nodes.Broker, mapping nodes.Mapping, root int64, at string, call runner.Call) error {
	deps := runner.Deps{Mapping: mapping, Walker: w.local}
	return broker.Do(ctx, nodes.Errand{
		ID:   fmt.Sprintf("%s:%d:%s", call.Kind(), root, at),
		Kind: call.Kind(), Group: nodes.GroupScan, Root: root, Once: true,
		Run: func(ctx context.Context) error { return call.Run(ctx, deps) },
	})
}

// Sweep implements scan.Walker.
func (w walker) Sweep(ctx context.Context, folder string, state scan.State, options scan.Options, emit func(context.Context, scan.Batch) error) (scan.Result, error) {
	mapping, broker := w.seam.mapping()
	root, found := rootID(mapping, folder)
	if broker == nil || !found {
		return w.local.Sweep(ctx, folder, state, options, emit)
	}
	call := &runner.Sweep{Root: root, State: state, Options: options, Emit: emit}
	err := w.do(ctx, broker, mapping, root, state.Cursor, call)
	return call.Out, err
}

// Directory implements scan.Walker.
func (w walker) Directory(ctx context.Context, folder, relative string, include func(string) bool) (scan.Batch, error) {
	mapping, broker := w.seam.mapping()
	root, found := rootID(mapping, folder)
	if broker == nil || !found {
		return w.local.Directory(ctx, folder, relative, include)
	}
	call := &runner.ReadDirectory{Root: root, Relative: relative, Include: include}
	err := w.do(ctx, broker, mapping, root, "dir/"+relative, call)
	return call.Out, err
}
