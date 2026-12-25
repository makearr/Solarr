package app

import (
	"context"
	"log/slog"
	"strconv"

	"github.com/makearr/Solarr/internal/api/auth"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/events"
	"github.com/makearr/Solarr/internal/platform/httpx"
	"github.com/makearr/Solarr/internal/platform/instancelink"
	"github.com/makearr/Solarr/internal/service/federation"
)

const federationPresenceJobType = jobs.Type("federation.presence")

const federationPresenceScheduleCron = "* * * * *"

var federationPresenceDefinition = jobs.Definition{
	Name: "Checking paired instances", Type: federationPresenceJobType, Pool: jobs.PoolHousekeeping, MaxAttempts: 1,
}

// newFederation builds this instance's side of its pairings.
func (p *process) newFederation() *federation.Service {
	wall := clock.NewSystem()
	budget := p.peerOutbound()
	return federation.New(federation.Config{
		Settings: p.cache, Clock: wall, Logger: p.logger,
		Name: func() string {
			if name := p.cache.Snapshot().InstanceName(); name != "" {
				return name
			}
			return hostName()
		},
		Dial: func(dialing federation.Dialing) (federation.Remote, error) {
			client, err := instancelink.New(instancelink.Config{
				BaseURL: dialing.BaseURL, Key: dialing.Key, UserAgent: httpx.UserAgent(p.build.Version), Clock: wall,
				Limiter: budget.limiter, Breaker: budget.breaker, Proxy: p.liveProxyPolicy(), Transport: dialing.Transport,
				Timeout: dialing.Timeout, InstanceID: p.cache.Snapshot().InstanceID(),
			})
			if err != nil {
				return nil, err
			}
			return client, nil
		},
		NewKey: auth.GenerateAPIKey,
		Changed: func(peerID int64) {
			p.bus.Publish(events.Event{Topic: events.TopicPeer, Entity: "peer:" + strconv.FormatInt(peerID, 10), Kind: "updated"})
		},
		Forget: library.NewPeers(p.library).Forget,
	})
}

type federationPresenceJob struct{ p *process }

func (j federationPresenceJob) Run(ctx context.Context, _ jobs.Job) error {
	j.p.federation.Presence(ctx)
	return nil
}

func (p *process) registerFederationJobs(registry *jobs.Registry, executor *jobs.Executor) error {
	if err := registry.Register(federationPresenceDefinition); err != nil {
		return err
	}
	executor.Handle(federationPresenceJobType, federationPresenceJob{p: p})
	return nil
}

// enqueueFederationPresence asks for one round, only where there is someone to ask.
func (p *process) enqueueFederationPresence(ctx context.Context) (jobs.EnqueueResult, error) {
	if len(p.cache.Snapshot().Peers()) == 0 {
		return jobs.EnqueueResult{}, nil
	}
	result, err := p.queue.Enqueue(ctx, jobs.Request{Type: federationPresenceJobType, ActionKey: "federation:presence", Priority: jobs.PriorityNormal})
	if err != nil {
		p.logger.Debug("presence round not queued", slog.Any("error", err))
	}
	return result, err
}
