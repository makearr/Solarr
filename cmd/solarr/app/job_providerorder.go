package app

import (
	"context"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/jobs"
)

const providerOrderJobType = jobs.Type("metadata.provider_order")

const providerOrderScheduleCron = "* * * * *"

var providerOrderDefinition = jobs.Definition{
	Name: "Applying the metadata provider order", Type: providerOrderJobType, Pool: jobs.PoolHousekeeping, MaxAttempts: 3,
}

// providerRanks is the order of every library's providers; one switched off has no place.
func (p *process) providerRanks() []library.ProviderRank {
	snapshot := p.cache.Snapshot()
	var ranks []library.ProviderRank
	for _, category := range snapshot.Categories() {
		for at, provider := range snapshot.MetadataSourcesFor(category) {
			ranks = append(ranks, library.ProviderRank{Provider: provider, CategoryID: category.ID, Rank: int64(at + 1)})
		}
	}
	return ranks
}

type providerOrderJob struct{ p *process }

func (j providerOrderJob) Run(ctx context.Context, _ jobs.Job) error {
	if err := library.SetProviderRanks(ctx, j.p.library, j.p.providerRanks()); err != nil {
		return err
	}
	return library.PlaceValues(ctx, j.p.library)
}

func (p *process) registerProviderOrderJobs(registry *jobs.Registry, executor *jobs.Executor) error {
	if err := registry.Register(providerOrderDefinition); err != nil {
		return err
	}
	executor.Handle(providerOrderJobType, providerOrderJob{p: p})
	return nil
}

// enqueueProviderOrder asks for the job only while the stored order is behind the settings or a pass is unfinished.
func (p *process) enqueueProviderOrder(ctx context.Context) (jobs.EnqueueResult, error) {
	due, err := library.ProviderOrderDue(ctx, p.library, p.providerRanks())
	if err != nil || !due {
		return jobs.EnqueueResult{}, err
	}
	return p.queue.Enqueue(ctx, jobs.Request{Type: providerOrderJobType, ActionKey: "metadata:provider_order", Priority: jobs.PriorityNormal})
}
