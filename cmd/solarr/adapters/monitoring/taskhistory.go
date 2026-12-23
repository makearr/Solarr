package monitoring

import (
	"context"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/statistics"
	"github.com/makearr/Solarr/internal/jobs"
)

// TaskHistory satisfies apiserver.TaskHistory over the hours kept in statistics.db.
type TaskHistory struct {
	Log  *statistics.TaskHours
	Runs jobs.History
}

// Hours lists what ran from a time on.
func (a TaskHistory) Hours(ctx context.Context, since time.Time) ([]apiserver.TaskHourRow, error) {
	hours, err := a.Log.Since(ctx, since)
	if err != nil {
		return nil, err
	}
	rows := make([]apiserver.TaskHourRow, len(hours))
	for i, hour := range hours {
		rows[i] = apiserver.TaskHourRow{JobType: hour.JobType, HourStartUnix: hour.HourStart.Unix(), RunMs: hour.RunMs, Runs: hour.Runs}
	}
	return rows, nil
}

// Longest lists the longest single runs that began since a time.
func (a TaskHistory) Longest(ctx context.Context, since time.Time, limit int) ([]apiserver.TaskRunRow, error) {
	runs, err := a.Runs.LongestRuns(ctx, since, limit)
	if err != nil {
		return nil, err
	}
	rows := make([]apiserver.TaskRunRow, len(runs))
	for i, run := range runs {
		rows[i] = apiserver.TaskRunRow{JobType: string(run.JobType), StartedUnix: run.StartedAt.Unix(), DurationSeconds: int64(run.Duration / time.Second), Outcome: string(run.Outcome)}
	}
	return rows, nil
}
