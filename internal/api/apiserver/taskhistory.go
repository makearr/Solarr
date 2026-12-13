package apiserver

import (
	"cmp"
	"context"
	"net/http"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/api/authz"
	"github.com/makearr/Solarr/internal/jobs"
)

// TaskHourRow is the time one kind of job ran in one hour.
type TaskHourRow struct {
	JobType       string
	HourStartUnix int64
	RunMs, Runs   int64
}

// TaskRunRow is one single run of a job; Outcome is the recorded one ("succeeded", "yielded", "failed", ...).
type TaskRunRow struct {
	JobType         string
	StartedUnix     int64
	DurationSeconds int64
	Outcome         string
}

// TaskHistory is what the workers did, hour by hour; cmd/solarr/adapters answers it from statistics.db and jobs.db.
type TaskHistory interface {
	Hours(ctx context.Context, since time.Time) ([]TaskHourRow, error)
	// Longest answers the longest single runs that began since a time, longest first.
	Longest(ctx context.Context, since time.Time, limit int) ([]TaskRunRow, error)
}

// longestRunsShown is how many single runs the scheduler overview lists.
const longestRunsShown = 5

// taskHistoryDays is how far back the scheduler's heatmap looks.
const taskHistoryDays = 7

// GetTaskHistory answers the last seven days of job run time, per hour and kind of job.
func (s *Server) GetTaskHistory(w http.ResponseWriter, r *http.Request) {
	if _, err := authz.FromContext(r.Context()); err != nil {
		writeError(w, s.logger, err)
		return
	}
	body := gen.TaskHistory{Hours: []gen.TaskHour{}}
	if s.taskHistory == nil {
		writeJSON(w, s.logger, http.StatusOK, body)
		return
	}
	since := s.auth.Clock.Now().Add(-taskHistoryDays * 24 * time.Hour).Truncate(time.Hour)
	rows, err := s.taskHistory.Hours(r.Context(), since)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	for _, row := range rows {
		body.Hours = append(body.Hours, gen.TaskHour{HourStart: row.HourStartUnix, JobType: row.JobType, Name: s.jobShownAs(row.JobType), RunMs: row.RunMs, Runs: row.Runs})
	}
	longest, err := s.taskHistory.Longest(r.Context(), since, longestRunsShown)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	for _, run := range longest {
		body.LongestRuns = append(body.LongestRuns, gen.TaskRun{
			JobType: run.JobType, Name: s.jobShownAs(run.JobType), StartedAt: run.StartedUnix, DurationSeconds: run.DurationSeconds,
			Outcome: runOutcome(run.Outcome),
		})
	}
	writeJSON(w, s.logger, http.StatusOK, body)
}

// scheduleName is the display name of the schedule entry a job's run time is shown under; empty when it has none.
func (s *Server) scheduleName(key string) string {
	if key == "" || s.scheduler == nil {
		return ""
	}
	return s.findTask(key).Name
}

// jobShownAs is what the scheduler calls a kind of job: the schedule entry it runs under, else its own name.
func (s *Server) jobShownAs(jobType string) string {
	if s.jobDefs == nil {
		return jobType
	}
	definition, found := s.jobDefs.Lookup(jobs.Type(jobType))
	if !found {
		return jobType
	}
	return cmp.Or(s.scheduleName(definition.Task), definition.Name, jobType)
}

// runOutcome is how a recorded attempt outcome reads in the overview.
func runOutcome(recorded string) gen.TaskRunOutcome {
	switch jobs.Outcome(recorded) {
	case jobs.OutcomeSucceeded:
		return gen.TaskRunOutcomeFinished
	case jobs.OutcomeYielded:
		return gen.TaskRunOutcomeYielded
	default:
		return gen.TaskRunOutcomeFailed
	}
}
