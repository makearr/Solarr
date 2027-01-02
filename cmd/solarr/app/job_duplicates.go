package app

import (
	"context"
	"log/slog"

	"github.com/makearr/Solarr/cmd/solarr/adapters/workcatalog"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/statistics"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/service/duplicates"
)

// workMerger is what folds one work into another, for a person and for the pass alike.
func (p *process) workMerger() workcatalog.WorkMerger {
	return workcatalog.WorkMerger{
		Identity: library.NewIdentity(p.library), History: statistics.NewHistory(p.statistics), Registry: p.media, Logger: p.logger,
	}
}

// registerDuplicateWorksJob wires the pass that folds works the sources list under two ids.
func (p *process) registerDuplicateWorksJob(registry *jobs.Registry, executor *jobs.Executor) error {
	if err := registry.Register(duplicates.Definition); err != nil {
		return err
	}
	executor.Handle(duplicates.JobType, duplicates.Service{
		Works: library.NewIdentity(p.library), Folder: p.workMerger(), Media: p.media, Logger: p.logger,
		Again: func(ctx context.Context) error {
			_, err := duplicates.Enqueue(ctx, p.queue)
			return err
		},
	})
	return nil
}

// enqueueDuplicateWorks submits one pass; registered as a task, so it also runs on its own schedule.
func (p *process) enqueueDuplicateWorks(ctx context.Context) (jobs.EnqueueResult, error) {
	result, err := duplicates.Enqueue(ctx, p.queue)
	if err != nil {
		p.logger.Warn("enqueue duplicate works pass", slog.Any("error", err))
	}
	return result, err
}

// compareAfterRefresh has a work whose facts were just read compared with its namesakes, so that a follow adding one
// work under two ids ends with one.
func (p *process) compareAfterRefresh(ctx context.Context, workID int64) {
	if err := library.NewIdentity(p.library).Recheck(ctx, workID); err != nil {
		p.logger.Warn("work not marked for comparing", slog.Int64("work_id", workID), slog.Any("error", err))
		return
	}
	_, _ = p.enqueueDuplicateWorks(ctx)
}
