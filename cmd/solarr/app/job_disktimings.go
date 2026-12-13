package app

import (
	"context"
	"fmt"

	"github.com/makearr/Solarr/internal/jobs"
)

// diskTimingsJobType is the registered type of the measurement of the root folders' timings.
const diskTimingsJobType = jobs.Type("disk.measure_timings")

var diskTimingsDefinition = jobs.Definition{
	Name: "Measuring disk timings", Type: diskTimingsJobType, Pool: jobs.PoolHousekeeping, MaxAttempts: 1,
}

type diskTimingsJob struct {
	run func(ctx context.Context) error
}

func (j diskTimingsJob) Run(ctx context.Context, _ jobs.Job) error { return j.run(ctx) }

func (p *process) registerDiskTimingsJob(registry *jobs.Registry, executor *jobs.Executor) error {
	if err := registry.Register(diskTimingsDefinition); err != nil {
		return err
	}
	executor.Handle(diskTimingsJobType, diskTimingsJob{run: p.disks.RunTimings})
	return nil
}

// startDiskTimings queues one measurement; a second while one waits or runs is the same work.
func (p *process) startDiskTimings(ctx context.Context) error {
	if _, err := p.queue.Enqueue(ctx, jobs.Request{
		Type: diskTimingsJobType, ActionKey: string(diskTimingsJobType), Priority: jobs.PriorityInteractive, Payload: []byte("{}"),
	}); err != nil {
		return fmt.Errorf("enqueue disk timings: %w", err)
	}
	return nil
}
