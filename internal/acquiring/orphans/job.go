package orphans

import (
	"context"
	"log/slog"

	"github.com/makearr/Solarr/internal/jobs"
)

// JobType recycles what nothing claims in Solarr's download categories.
const JobType = jobs.Type("downloads.orphan_cleanup")

// Definition runs in the background, one run at a time.
var Definition = jobs.Definition{Name: "Cleaning up unclaimed downloads", Type: JobType, Pool: jobs.PoolMaintenance, Mutating: true, MaxAttempts: 1}

// Enqueue submits one run; a second while one waits is the same work.
func Enqueue(ctx context.Context, queue *jobs.Queue) (jobs.EnqueueResult, error) {
	return queue.Enqueue(ctx, jobs.Request{Type: JobType, ActionKey: string(JobType), Priority: jobs.PriorityLow})
}

// Job is one scheduled run.
type Job struct {
	Finder Finder
	// Enabled is the user's switch, off until turned on.
	Enabled func() bool
	Logger  *slog.Logger
}

// Run recycles what nothing claims, or nothing while the switch is off.
func (j Job) Run(ctx context.Context, _ jobs.Job) error {
	if !j.Enabled() {
		return nil
	}
	report, removed, err := j.Finder.Run(ctx)
	switch {
	case report.Blocked != "":
		j.Logger.Warn("unclaimed downloads were not cleaned up",
			slog.String("reason", string(report.Blocked)), slog.String("client", report.BlockedClient))
	case removed > 0:
		j.Logger.Info("unclaimed downloads recycled", slog.Int("entries", removed))
	}
	return err
}
