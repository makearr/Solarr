package librarycheck

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/makearr/Solarr/internal/jobs"
)

// The job types: the daily re-evaluation, and the fix and undo runs a person asks for.
const (
	EvaluateJobType = jobs.Type("findings.evaluate")
	FixJobType      = jobs.Type("findings.fix")
)

// EvaluateDefinition judges the stored measurements again, so a changed check or an offline spell catches up.
var EvaluateDefinition = jobs.Definition{
	Name: "Checking the library for problems", Type: EvaluateJobType, Pool: jobs.PoolFiles, Mutating: true,
	MaxAttempts: 2, Task: "library_problems", Continues: true,
}

// FixDefinition is one fix or undo run; it is not retried, so nothing is removed twice.
var FixDefinition = jobs.Definition{
	Name: "Fixing library problems", Type: FixJobType, Pool: jobs.PoolFiles, Mutating: true, MaxAttempts: 1,
}

// FixPayload is one run: a fix of Selection, or an undo of the batch or of one finding.
type FixPayload struct {
	BatchID   string    `json:"batch_id"`
	Selection Selection `json:"selection"`
	Undo      bool      `json:"undo,omitempty"`
	FindingID int64     `json:"finding_id,omitempty"`
}

// yieldAfter is how long an evaluation runs before it makes way for a waiting job.
const yieldAfter = 2 * time.Minute

// EvaluateJob is the registered task.
type EvaluateJob struct {
	Engine        *Engine
	OthersWaiting func(ctx context.Context) bool
	resumeAt      int64
}

// Run implements jobs.Handler.
func (j *EvaluateJob) Run(ctx context.Context, request jobs.Job) error {
	started := j.Engine.Clock.Now()
	afterID := j.resumeAt
	j.resumeAt = 0
	next, err := j.Engine.Evaluate(ctx, afterID, func(n int) { request.Progress.Add(int64(n)) }, func() bool {
		return j.Engine.Clock.Now().Sub(started) >= yieldAfter && (j.OthersWaiting == nil || j.OthersWaiting(ctx))
	})
	if ctx.Err() != nil {
		return jobs.Retryablef("findings.context", string(EvaluateJobType), ctx.Err())
	}
	if err != nil {
		return err
	}
	if next != 0 {
		j.resumeAt = next
		return fmt.Errorf("findings: %w", jobs.ErrYield)
	}
	return nil
}

// Run implements jobs.Handler for FixJobType.
func (e *Engine) Run(ctx context.Context, request jobs.Job) error {
	var payload FixPayload
	if err := json.Unmarshal(request.Payload, &payload); err != nil {
		return fmt.Errorf("findings: payload: %w", err)
	}
	var outcome Outcome
	var err error
	if payload.Undo {
		outcome, err = e.Undo(ctx, payload.BatchID, payload.FindingID)
	} else {
		outcome, err = e.Fix(ctx, payload.BatchID, payload.Selection, func(n int) { request.Progress.Add(int64(n)) })
	}
	e.keepOutcome(payload, outcome)
	e.Logger.Info("library problems run", slog.String("batch_id", payload.BatchID), slog.Bool("undo", payload.Undo), slog.Int("done", outcome.Done), slog.Int("asked", outcome.Asked), slog.Any("kept", outcome.Kept))
	if errors.Is(err, context.Canceled) {
		return jobs.Retryablef("findings.context", string(FixJobType), err)
	}
	return err
}

// RunState is where a run stands; Lost says its report went with a restart.
type RunState struct {
	Finished, Lost bool
	Outcome        Outcome
}

// Report is what a finished run did.
type Report struct {
	Undo    bool
	Outcome Outcome
}

// keptReports is how many runs are remembered for the page that started them.
const keptReports = 20

func (e *Engine) keepOutcome(payload FixPayload, outcome Outcome) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.reports == nil {
		e.reports = map[string]Report{}
	}
	key := ReportKey(payload.BatchID, payload.Undo, payload.FindingID)
	if _, known := e.reports[key]; !known {
		e.reportOrder = append(e.reportOrder, key)
	}
	e.reports[key] = Report{Undo: payload.Undo, Outcome: outcome}
	if len(e.reportOrder) > keptReports {
		delete(e.reports, e.reportOrder[0])
		e.reportOrder = e.reportOrder[1:]
	}
}

// ActionKey is the job key of one run.
func ActionKey(batchID string, undo bool, findingID int64) string {
	return string(FixJobType) + ":" + ReportKey(batchID, undo, findingID)
}

// RunState answers what a run did. active says its job is still queued or running; a run with neither a job nor a report
// was lost with a restart, and what it fixed is read from the findings of its batch.
func (e *Engine) RunState(ctx context.Context, batchID string, undo bool, findingID int64, active bool) (RunState, error) {
	if report, found := e.Report(ReportKey(batchID, undo, findingID)); found {
		return RunState{Finished: true, Outcome: report.Outcome}, nil
	}
	state := RunState{Finished: !active, Lost: !active}
	if active || undo {
		return state, nil
	}
	after := int64(0)
	for {
		page, err := e.Findings.Batch(ctx, batchID, after, chunk)
		if err != nil {
			return RunState{}, err
		}
		for _, finding := range page {
			if _, ok := undoable(finding); ok {
				state.Outcome.Done++
			}
		}
		if len(page) < chunk {
			return state, nil
		}
		after = page[len(page)-1].ID
	}
}

// ReportKey names one run.
func ReportKey(batchID string, undo bool, findingID int64) string {
	return fmt.Sprintf("%s|%t|%d", batchID, undo, findingID)
}

// Report answers a finished run; false while it has not finished, or after a restart.
func (e *Engine) Report(key string) (Report, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	report, found := e.reports[key]
	return report, found
}
