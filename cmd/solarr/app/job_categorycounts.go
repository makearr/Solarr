package app

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/makearr/Solarr/cmd/solarr/adapters"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// categoryCountsJobType is the registered type of the category-counter sweep.
const categoryCountsJobType = jobs.Type("library.reconcile_category_counts")

// categoryCountsActionKey deduplicates the sweep: global, not per-category, so at
// most one may be active at a time (Invariant 16), the same shape music.EnrichJob
// uses for its own global sweep.
const categoryCountsActionKey = "library.reconcile_category_counts"

var categoryCountsDefinition = jobs.Definition{
	Type: categoryCountsJobType, Pool: jobs.PoolHousekeeping, Mutating: true, MaxAttempts: 3,
}

// categoryCountsJob recomputes each category's works/files counters from settings.db's categories and roots; wiring only, since internal/db/library does not know settings.db (ADR-25).
type categoryCountsJob struct {
	counters library.CategoryCounters
	cache    *settings.Cache
	logger   *slog.Logger
	// duplicates and suggester count what only the rules of settings.db can find; a library one fails on keeps its last figure.
	duplicates adapters.Duplicates
	suggester  adapters.Suggester
}

// duplicateCountLimit bounds the groups one library's duplicate figure reads.
const duplicateCountLimit = 500

func (j categoryCountsJob) Run(ctx context.Context, _ jobs.Job) error {
	snapshot := j.cache.Snapshot()

	rootsByCategory := make(map[int64][]int64)
	for _, categoryRoot := range snapshot.CategoryRoots() {
		rootsByCategory[categoryRoot.CategoryID] = append(rootsByCategory[categoryRoot.CategoryID], categoryRoot.RootFolderID)
	}

	categories := snapshot.Categories()
	scopes := make([]library.CategoryScope, len(categories))
	for index, category := range categories {
		roots := rootsByCategory[category.ID]
		var offline []int64
		for _, rootFolderID := range roots {
			if root, found := snapshot.RootFolder(rootFolderID); found && !root.Online {
				offline = append(offline, rootFolderID)
			}
		}
		scopes[index] = library.CategoryScope{
			CategoryID: category.ID, RootFolderIDs: roots, OfflineRootFolderIDs: offline, MediaType: category.MediaType,
		}
		if category.MediaType == "music" && category.MusicVideos {
			scopes[index].WantedVideoSubtypes = music.VideoSubtypes()
		}
	}

	corrections, err := j.counters.Reconcile(ctx, scopes)
	if err != nil {
		return fmt.Errorf("reconcile category counters: %w", err)
	}
	for _, scope := range scopes {
		j.recordRuleFigures(ctx, scope)
	}
	j.logger.Info("category counters reconciled",
		slog.Int("categories", len(scopes)), slog.Int("corrections", len(corrections)))
	return nil
}

// recordRuleFigures counts a library's duplicate tracks and the works that belong in another library for the Manage > Files tabs.
func (j categoryCountsJob) recordRuleFigures(ctx context.Context, scope library.CategoryScope) {
	figures := map[string]int64{}
	if groups, err := j.duplicates.Duplicates(ctx, scope.CategoryID, scope.RootFolderIDs, duplicateCountLimit); err != nil {
		j.logger.Warn("count duplicate tracks", slog.Int64("category", scope.CategoryID), slog.Any("error", err))
	} else {
		figures[library.MetricFilesDuplicates] = int64(len(groups))
	}
	if check, err := j.suggester.Check(ctx, scope.CategoryID); err != nil {
		j.logger.Warn("count works that belong elsewhere", slog.Int64("category", scope.CategoryID), slog.Any("error", err))
	} else {
		figures[library.MetricFilesBelongsElsewhere] = int64(len(check.Misplaced))
	}
	if _, err := j.counters.Record(ctx, scope.CategoryID, figures); err != nil {
		j.logger.Warn("record check figures", slog.Int64("category", scope.CategoryID), slog.Any("error", err))
	}
}

// registerCategoryCountsJob wires the sweep into the registry and the executor.
func (p *process) registerCategoryCountsJob(registry *jobs.Registry, executor *jobs.Executor) error {
	if err := registry.Register(categoryCountsDefinition); err != nil {
		return err
	}
	job := categoryCountsJob{
		counters: library.NewCategoryCounters(p.library, clock.NewSystem()),
		cache:    p.cache,
		logger:   p.logger,
		duplicates: adapters.Duplicates{
			Store: library.NewDuplicates(p.library), Settings: p.cache, ByName: adapters.MediaTypes{Registry: p.media}.DuplicatesByName,
		},
		suggester: p.suggester(),
	}
	executor.Handle(categoryCountsJobType, job)
	return nil
}

// enqueueCategoryCounts submits one sweep, also scheduled via jobs.TaskRunner (todo 4.19); normal priority because every count on screen waits for it and low queued behind rescans.
func (p *process) enqueueCategoryCounts(ctx context.Context) (jobs.EnqueueResult, error) {
	result, err := p.queue.Enqueue(ctx, jobs.Request{
		Type: categoryCountsJobType, ActionKey: categoryCountsActionKey, Priority: jobs.PriorityNormal,
		Payload: []byte("{}"),
	})
	if err != nil {
		p.logger.Warn("enqueue category counters", slog.Any("error", err))
	}
	return result, err
}

// libraryIDsOf answers, each time it is asked, the libraries of mediaType as the settings hold them then.
func (p *process) libraryIDsOf(mediaType string) func() []int64 {
	return func() []int64 { return p.cache.Snapshot().CategoryIDsOf(mediaType) }
}
