package app

import (
	"context"
	"maps"
	"path"
	"slices"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/scanning/scan"
)

// identifySourceDue queues the folders whose files a source named a time for, once it has passed.
func (p *process) identifySourceDue(ctx context.Context) (jobs.EnqueueResult, error) {
	var last jobs.EnqueueResult
	rows, err := library.NewUnidentified(p.library).SourceWaiting(ctx)
	if err != nil {
		return last, err
	}
	now := p.now().Unix()
	due := map[int64]map[string]bool{}
	for _, row := range rows {
		if row.Until > now {
			continue
		}
		if due[row.RootFolderID] == nil {
			due[row.RootFolderID] = map[string]bool{}
		}
		due[row.RootFolderID][path.Dir(row.RelPath)] = true
	}
	for rootID, folders := range due {
		categories := p.cache.Snapshot().CategoriesForRootFolder(rootID)
		if len(categories) == 0 {
			continue
		}
		directories := slices.Sorted(maps.Keys(folders))
		for chunk := range slices.Chunk(directories, identifyRetryDirectoriesPerScan) {
			if last, err = scan.EnqueueDirectories(ctx, p.queue, rootID, categories[0], chunk); err != nil {
				return last, err
			}
		}
	}
	return last, nil
}
