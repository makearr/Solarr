package app

import (
	"context"
	"log/slog"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/jobs"
)

// tagCountsJobType is the registered type of the tag count sweep.
const tagCountsJobType = jobs.Type("library.reconcile_tag_counts")

// tagCountsActionKey deduplicates the sweep: one pass over every library at a time.
const tagCountsActionKey = "library.reconcile_tag_counts"

var tagCountsDefinition = jobs.Definition{
	Type: tagCountsJobType, Pool: jobs.PoolHousekeeping, Mutating: true, MaxAttempts: 3, Task: "tag_counts",
}

// tagCountsJob repairs the per-library tag counts the triggers keep; a drift found means a writer they missed, so it is logged.
type tagCountsJob struct {
	counts library.TagCounts
	logger *slog.Logger
}

func (j tagCountsJob) Run(ctx context.Context, _ jobs.Job) error {
	drifts, err := j.counts.Reconcile(ctx)
	for _, drift := range drifts {
		j.logger.Warn("tag count drifted", slog.Int64("category", drift.CategoryID), slog.Int64("tag", drift.TagID),
			slog.Int64("was", drift.Was), slog.Int64("now", drift.Now))
	}
	if err != nil {
		return err
	}
	j.logger.Info("tag counts reconciled", slog.Int("corrections", len(drifts)))
	return nil
}

// registerTagCountsJob wires the sweep into the registry and the executor.
func (p *process) registerTagCountsJob(registry *jobs.Registry, executor *jobs.Executor) error {
	if err := registry.Register(tagCountsDefinition); err != nil {
		return err
	}
	executor.Handle(tagCountsJobType, tagCountsJob{counts: library.NewTagCounts(p.library), logger: p.logger})
	return nil
}

// enqueueTagCounts submits one sweep; registered as a task, so it runs on its schedule.
func (p *process) enqueueTagCounts(ctx context.Context) (jobs.EnqueueResult, error) {
	result, err := p.queue.Enqueue(ctx, jobs.Request{
		Type: tagCountsJobType, ActionKey: tagCountsActionKey, Priority: jobs.PriorityLow, Payload: []byte("{}"),
	})
	if err != nil {
		p.logger.Warn("enqueue tag counts", slog.Any("error", err))
	}
	return result, err
}
