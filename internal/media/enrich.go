package media

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/makearr/Solarr/internal/jobs"
)

// EnrichJobType is the registered type of the job that asks a new work's slow providers after a fast add.
const EnrichJobType = jobs.Type("works.enrich_work")

// EnrichDefinition declares the job: background metadata work, one work, retried on transient failure.
var EnrichDefinition = jobs.Definition{Name: "Enriching a new work", Type: EnrichJobType, Pool: jobs.PoolMetadata, Mutating: true, MaxAttempts: 3}

// EnrichPayload names the work whose slow providers are asked.
type EnrichPayload struct {
	MediaType string `json:"media_type"`
	WorkID    int64  `json:"work_id"`
}

// EnqueueEnrich queues one low-priority read of a work through every provider; asking twice while one waits is one job.
func EnqueueEnrich(ctx context.Context, queue *jobs.Queue, mediaType string, workID int64) (jobs.EnqueueResult, error) {
	payload, err := json.Marshal(EnrichPayload{MediaType: mediaType, WorkID: workID})
	if err != nil {
		return jobs.EnqueueResult{}, err
	}
	return queue.Enqueue(ctx, jobs.Request{
		Type: EnrichJobType, ActionKey: fmt.Sprintf("%s:%s:%d", EnrichJobType, mediaType, workID), Priority: jobs.PriorityLow, Payload: payload,
	})
}

// EnrichJob reads a work again through its type's refresh, which asks every provider of the library.
type EnrichJob struct {
	// Refresh is each media type's read of one work again.
	Refresh map[string]func(ctx context.Context, workID int64) error
	// Done is told a work was read again; nil tells no one.
	Done func(ctx context.Context, workID int64)
}

// Run implements jobs.Handler.
func (j EnrichJob) Run(ctx context.Context, job jobs.Job) error {
	var payload EnrichPayload
	if err := json.Unmarshal(job.Payload, &payload); err != nil {
		return jobs.Terminalf("works.enrich.payload", string(job.Type), err)
	}
	refresh, ok := j.Refresh[payload.MediaType]
	if !ok {
		return jobs.Terminalf("works.enrich.type", string(job.Type), fmt.Errorf("no refresh for media type %q", payload.MediaType))
	}
	if err := refresh(ctx, payload.WorkID); err != nil {
		return jobs.Retryablef("works.enrich.refresh", string(job.Type), err)
	}
	if j.Done != nil {
		j.Done(ctx, payload.WorkID)
	}
	return nil
}
