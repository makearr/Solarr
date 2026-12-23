package workcatalog

import (
	"context"
	"encoding/json"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/jobs"
)

// RemovedWorkJob answers whether a job was about one work that is no longer there; a job names it as work_id.
func RemovedWorkJob(opened *store.Store) func(context.Context, jobs.Job) bool {
	return func(ctx context.Context, job jobs.Job) bool {
		var payload struct {
			WorkID int64 `json:"work_id"`
		}
		if err := json.Unmarshal(job.Payload, &payload); err != nil || payload.WorkID <= 0 {
			return false
		}
		return library.WorkRemoved(ctx, opened, payload.WorkID)
	}
}
