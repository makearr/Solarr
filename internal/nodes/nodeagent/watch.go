package nodeagent

import (
	"context"
	"path"
	"slices"
	"time"

	"github.com/makearr/Solarr/internal/api/apiclient/gen"
	"github.com/makearr/Solarr/internal/scanning/watch"
)

const (
	// watchBudget bounds the folders one instance's roots are watched with.
	watchBudget = 8192
	watchQuiet  = 5 * time.Second
	watchWait   = time.Minute
	replanEvery = time.Hour
	// maxChanged is how many folders one report names before the root is scanned instead.
	maxChanged = 500
)

// watching is the change watch of one instance's roots as they are mapped here.
type watching struct {
	roots []watch.Root
	stop  context.CancelFunc
	done  chan struct{}
}

// watch keeps the roots the instance names under watch, starting over when they or their places change.
func (m *master) watch(working context.Context, ids []int64) {
	if m.agent.config.Watcher == nil {
		return
	}
	var roots []watch.Root
	mapping := m.roots()
	for _, id := range slices.Sorted(slices.Values(ids)) {
		if folder, here := mapping[id]; here {
			roots = append(roots, watch.Root{ID: id, Path: folder})
		}
	}
	if m.watcher != nil && slices.Equal(m.watcher.roots, roots) {
		return
	}
	m.stopWatching()
	if len(roots) == 0 {
		return
	}
	notifier, err := m.agent.config.Watcher()
	if err != nil {
		m.agent.logger.Warn("folders not watched", "master", m.name, "error", err)
		return
	}
	ctx, stop := context.WithCancel(working)
	one := &watching{roots: roots, stop: stop, done: make(chan struct{})}
	m.watcher = one
	service := watch.New(watch.Config{
		Notifier: notifier, Clock: m.agent.config.Clock, Logger: m.agent.logger, Quiet: watchQuiet, MaxWait: watchWait,
		Roots: func() []watch.Root { return roots },
		Directories: func(ctx context.Context, id int64) ([]watch.DirRecord, error) {
			return m.directories(ctx, roots, id), nil
		},
		Subdirectories: m.subdirectories,
		Budget:         func() int { return watchBudget },
		Dirty: func(ctx context.Context, id int64, directories []string) {
			m.reportChanged(ctx, id, directories, len(directories) > maxChanged)
		},
	})
	go func() {
		defer close(one.done)
		defer func() { _ = notifier.Close() }()
		replanned := make(chan struct{})
		go func() {
			defer close(replanned)
			for first := true; ; first = false {
				if err := service.Replan(ctx); err != nil && ctx.Err() == nil {
					m.agent.logger.Warn("folders not watched", "master", m.name, "error", err)
				}
				// What changed before the watch began, or while the node was away, was seen by nobody.
				for _, root := range roots {
					if first && ctx.Err() == nil {
						m.reportChanged(ctx, root.ID, nil, true)
					}
				}
				if m.agent.config.Clock.Sleep(ctx, replanEvery) != nil {
					return
				}
			}
		}()
		service.Run(ctx)
		<-replanned
	}()
}

// reportChanged tells the instance of changed folders, or to look through the whole root.
func (m *master) reportChanged(ctx context.Context, root int64, directories []string, whole bool) {
	body := gen.NodeChanges{InstanceId: m.agent.config.ID, RootFolderId: root, Directories: directories, Full: whole}
	if whole {
		body.Directories = []string{}
	}
	if err := m.calls.Changes(ctx, body); err != nil && ctx.Err() == nil {
		m.agent.logger.Warn("changes not reported", "master", m.name, "error", err)
	}
}

func (m *master) stopWatching() {
	if m.watcher == nil {
		return
	}
	m.watcher.stop()
	<-m.watcher.done
	m.watcher = nil
}

// directories walks a root for the folders below it, the node having no records to take them from.
func (m *master) directories(ctx context.Context, roots []watch.Root, id int64) []watch.DirRecord {
	at := slices.IndexFunc(roots, func(root watch.Root) bool { return root.ID == id })
	if at < 0 {
		return nil
	}
	var out []watch.DirRecord
	queue := []string{""}
	for len(queue) > 0 && len(out) < watchBudget && ctx.Err() == nil {
		rel := queue[0]
		queue = queue[1:]
		for _, name := range m.subdirectories(path.Join(roots[at].Path, rel)) {
			child := path.Join(rel, name)
			queue = append(queue, child)
			out = append(out, watch.DirRecord{Rel: child})
		}
	}
	return out
}

// subdirectories lists the folders inside one, hidden ones (the recycle bin among them) left out.
func (m *master) subdirectories(absolute string) []string {
	entries, err := m.agent.config.FS.ReadDir(absolute)
	if err != nil {
		return nil
	}
	var names []string
	for _, entry := range entries {
		if entry.IsDir && entry.Name != "" && entry.Name[0] != '.' {
			names = append(names, entry.Name)
		}
	}
	return names
}
