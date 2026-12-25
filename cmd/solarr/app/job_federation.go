package app

import (
	"context"
	"log/slog"
	"net/netip"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/makearr/Solarr/internal/api/auth"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/metadata/metacache"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/egress"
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
		Rank:   p.rankProviders,
		Answers: func(ctx context.Context, kind, externalID string) (instancelink.CachedAnswer, bool) {
			entry, err := metacache.New(p.metadata).Peek(ctx, kind, externalID)
			if err != nil {
				return instancelink.CachedAnswer{}, false
			}
			return instancelink.CachedAnswer{Source: entry.Source, Body: entry.Body, FetchedAt: entry.FetchedAt}, true
		},
		Catalog:     library.NewPeers(p.library),
		FS:          p.fsys,
		Hash:        library.QuickHash,
		Providers:   p.askedProviders,
		CanDownload: p.canDownload,
		PublicIP:    p.federationAddress(wall),
		Divide: func(parts map[string]int) {
			divisors := make(map[string]int, len(parts))
			for provider, ways := range parts {
				divisors[bucketOf(provider)] = ways
			}
			p.outbound().limiter.SetDivisors(divisors)
		},
	})
}

// publicAddressEvery is how old the answer of an address lookup may get.
const publicAddressEvery = 15 * time.Minute

// askedProviders are the metadata providers this instance may call.
func (p *process) askedProviders() []string {
	snapshot := p.cache.Snapshot()
	var providers []string
	for _, provider := range settings.AllMetadataProviders() {
		if snapshot.ProviderEnabled(provider.Key) && (!provider.NeedsKey || snapshot.ProviderKeyStored(provider.Key)) {
			providers = append(providers, provider.Key)
		}
	}
	return providers
}

func (p *process) canDownload(ctx context.Context) bool {
	if p.cache.Snapshot().SolarrMode().DownloadsPaused() {
		return false
	}
	downloaders, err := p.cache.Downloaders(ctx)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(downloaders, func(downloader settings.Downloader) bool { return downloader.Enabled })
}

// federationAddress asks the echo services in order and answers the first that knows; empty is unknown.
func (p *process) federationAddress(wall clock.Clock) func(context.Context) string {
	var mu sync.Mutex
	probers := map[string]*egress.Prober{}
	return func(ctx context.Context) string {
		for _, endpoint := range p.cache.Snapshot().PublicIPURLs() {
			mu.Lock()
			prober := probers[endpoint]
			if prober == nil {
				prober = egress.New(egress.Config{Endpoint: endpoint, Interval: publicAddressEvery, Client: p.publicIPClient(), Clock: wall, Logger: p.logger})
				probers[endpoint] = prober
			}
			mu.Unlock()
			status := prober.Demand(ctx)
			if address, err := netip.ParseAddr(status.PublicIP); err == nil && status.Err == "" {
				return address.String()
			}
		}
		return ""
	}
}

// rankProviders keeps the order of every library's providers beside the works, so that two linked instances settle a
// field by it; with nothing linked the newest value wins, as without peers.
func (p *process) rankProviders(ctx context.Context) {
	snapshot := p.cache.Snapshot()
	var ranks []library.ProviderRank
	linked := slices.ContainsFunc(snapshot.PeerLibraries(), func(link settings.PeerLibrary) bool {
		peer, found := snapshot.Peer(link.PeerID)
		return found && peer.State == settings.PeerActive && link.Direction != settings.PeerDirectionOff
	})
	if linked {
		for _, category := range snapshot.Categories() {
			for at, provider := range snapshot.MetadataSourcesFor(category) {
				ranks = append(ranks, library.ProviderRank{Provider: provider, CategoryID: category.ID, Rank: int64(at + 1)})
			}
		}
	}
	if err := library.SetProviderRanks(ctx, p.library, ranks); err != nil {
		p.logger.Warn("the provider order was not stored", slog.Any("error", err))
	}
}

// metadataCache is the metadata cache with the paired instances as its peers.
func (p *process) metadataCache() metacache.Cache {
	return metacache.New(p.metadata).Counting(&p.metadataLookups).Sharing(peerCache{p})
}

// peerCache reads the federation service at each call: the clients are built before it.
type peerCache struct{ p *process }

func (c peerCache) Ask(ctx context.Context, kind, externalID string, maxAge time.Duration) (metacache.Entry, bool) {
	if c.p.federation == nil {
		return metacache.Entry{}, false
	}
	answer, found := c.p.federation.Ask(ctx, kind, externalID, maxAge)
	return metacache.Entry{Source: answer.Source, Body: answer.Body, FetchedAt: answer.FetchedAt}, found
}

func (c peerCache) Fetching(kind, externalID string) func() {
	if c.p.federation == nil {
		return func() {}
	}
	return c.p.federation.Fetching(kind, externalID)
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
