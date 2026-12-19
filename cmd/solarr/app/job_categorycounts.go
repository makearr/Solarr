package app

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// categoryCountsJobType is the registered type of the category-counter sweep.
const categoryCountsJobType = jobs.Type("library.reconcile_category_counts")

// categoryCountsActionKey deduplicates the sweep: global, not per-category, so at
// most one may be active at a time (Invariant 16), the same shape music.EnrichJob
// uses for its own global sweep.
const categoryCountsActionKey = "library.reconcile_category_counts"

var categoryCountsDefinition = jobs.Definition{
	Type: categoryCountsJobType, Pool: jobs.PoolHousekeeping, Mutating: true, MaxAttempts: 3, Task: "category_counts",
}

// categoryCountsJob recomputes each category's works/files counters from settings.db's categories and roots; wiring only, since internal/db/library does not know settings.db (ADR-25).
type categoryCountsJob struct {
	counters library.CategoryCounters
	cache    *settings.Cache
	logger   *slog.Logger
	// videoSubtypes are the optional wanted video subtypes each media type declares.
	videoSubtypes map[string][]string
}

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
		if category.MusicVideos {
			scopes[index].WantedVideoSubtypes = j.videoSubtypes[category.MediaType]
		}
	}

	counters := j.counters
	counters.OnScope = func(scopeKey string, elapsed time.Duration) {
		if elapsed > categoryCountsSlowScope {
			j.logger.Warn("category counters slow", slog.String("scope", scopeKey), slog.Duration("elapsed", elapsed))
		}
	}
	corrections, err := counters.Reconcile(ctx, scopes)
	if err != nil {
		return fmt.Errorf("reconcile category counters: %w", err)
	}
	j.logger.Info("category counters reconciled",
		slog.Int("categories", len(scopes)), slog.Int("corrections", len(corrections)))
	return nil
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
	}
	job.videoSubtypes = map[string][]string{}
	for _, descriptor := range p.media.Descriptors() {
		job.videoSubtypes[string(descriptor.Key)] = descriptor.OptionalVideoSubtypes
	}
	executor.Handle(categoryCountsJobType, job)
	return nil
}

// categoryCountsSlowScope is how long one library's recount may take before the log names it.
const categoryCountsSlowScope = 10 * time.Second

// categoryCountsEventGap keeps a burst of moves, imports and additions to one recount.
const categoryCountsEventGap = 5 * time.Minute

// requestCategoryCounts is what an event (a move, an import, a library addition) asks for; the schedule and "Run now" use enqueueCategoryCounts, which has no gap.
func (p *process) requestCategoryCounts(ctx context.Context) {
	_, _ = p.submitCategoryCounts(ctx, categoryCountsEventGap)
}

// enqueueCategoryCounts submits one sweep, also scheduled via jobs.TaskRunner (todo 4.19); normal priority because every count on screen waits for it and low queued behind rescans.
func (p *process) enqueueCategoryCounts(ctx context.Context) (jobs.EnqueueResult, error) {
	return p.submitCategoryCounts(ctx, 0)
}

func (p *process) submitCategoryCounts(ctx context.Context, gap time.Duration) (jobs.EnqueueResult, error) {
	result, err := p.queue.Enqueue(ctx, jobs.Request{
		Type: categoryCountsJobType, ActionKey: categoryCountsActionKey, Priority: jobs.PriorityNormal,
		Payload: []byte("{}"), MinGap: gap,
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
