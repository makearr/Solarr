package app

import (
	"context"
	"errors"
	"log/slog"

	"github.com/makearr/Solarr/cmd/solarr/adapters/arrlink"
	"github.com/makearr/Solarr/cmd/solarr/adapters/settingsview"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/metadata/hardcover"
	"github.com/makearr/Solarr/internal/metadata/listenbrainz"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
	"github.com/makearr/Solarr/internal/metadata/openlibrary"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/httpx"
	"github.com/makearr/Solarr/internal/service/importlist"
)

// importListService is import lists for every media type: the API's preview and check, and the sync.
func (p *process) importListService() importlist.Service {
	p.tvService()
	wall := clock.NewSystem()
	return importlist.Service{
		Lists: p.cache, Records: library.NewImportLists(p.library), Exclusions: library.NewExclusions(p.library),
		Works: library.NewSeries(p.library), Libraries: settingsview.Categories{Cache: p.cache}, Media: p.media,
		Catalogue: importlist.NewCatalogue(p.anilistShared, p.tmdbShared, func() importlist.Season { return importlist.SeasonOf(wall.Now()) }).WithStash(p.stashServers()).WithMDBList(p.mdblistLists()).
			WithHardcover(hardcover.New(p.providerClient(providerHardcover, nil, httpx.ClientConfig{}), p.providerKey(settings.BookSourceHardcover))).
			WithMusicBrainzCollections(musicBrainzCollections{provider: p.musicBrainzProvider()}).
			WithListenBrainz(listenbrainz.New(p.providerClient(providerListenBrainz, nil, httpx.ClientConfig{}))).
			WithOpenLibrary(openlibrary.New(p.providerClient(providerOpenLibrary, nil, httpx.ClientConfig{}))),
		Clock: wall, Logger: p.logger,
		AfterAdd: func(ctx context.Context) { p.requestCategoryCounts(ctx) },
	}
}

// registerImportListJob wires the sync that adds what enabled import lists name.
func (p *process) registerImportListJob(registry *jobs.Registry, executor *jobs.Executor) error {
	if err := registry.Register(importlist.Definition); err != nil {
		return err
	}
	executor.Handle(importlist.JobType, p.importListService())
	return nil
}

// enqueueImportListSync submits the sweep of the lists that are due; registered as a task, so it runs hourly.
func (p *process) enqueueImportListSync(ctx context.Context) (jobs.EnqueueResult, error) {
	result, err := importlist.Enqueue(ctx, p.queue, 0)
	if err != nil {
		p.logger.Warn("enqueue import list sync", slog.Any("error", err))
	}
	return result, err
}

// arrPushJob sends the monitoring of what an import brought in back to the connections that asked for it.
var arrPushJob = jobs.Definition{Name: "Keeping monitoring in step with the *Arrs", Type: "arr.push", Pool: jobs.PoolMetadata, Mutating: true, MaxAttempts: 1}

// registerArrPushJob wires that send.
func (p *process) registerArrPushJob(registry *jobs.Registry, executor *jobs.Executor) error {
	if err := registry.Register(arrPushJob); err != nil {
		return err
	}
	executor.Handle(arrPushJob.Type, p.arrSync())
	return nil
}

func (p *process) enqueueArrPush(ctx context.Context) (jobs.EnqueueResult, error) {
	return p.queue.Enqueue(ctx, jobs.Request{Type: arrPushJob.Type, ActionKey: string(arrPushJob.Type), Priority: jobs.PriorityLow, Payload: []byte("{}")})
}

// prowlarrSyncJob keeps the indexers of the connected Prowlarrs in step with the options each connection has set.
var prowlarrSyncJob = jobs.Definition{Name: "Syncing Prowlarr indexers", Type: "prowlarr.sync", Pool: jobs.PoolMetadata, Mutating: true, MaxAttempts: 1}

// registerProwlarrSyncJob wires that sync.
func (p *process) registerProwlarrSyncJob(registry *jobs.Registry, executor *jobs.Executor) error {
	if err := registry.Register(prowlarrSyncJob); err != nil {
		return err
	}
	executor.Handle(prowlarrSyncJob.Type, arrlink.Prowlarr{Cache: p.cache, List: p.listProwlarr, Proxies: p.listProwlarrProxies, Lidarr: p.arrClientFactory(), Clock: clock.NewSystem(), Logger: p.logger})
	return nil
}

func (p *process) enqueueProwlarrSync(ctx context.Context) (jobs.EnqueueResult, error) {
	return p.queue.Enqueue(ctx, jobs.Request{Type: prowlarrSyncJob.Type, ActionKey: string(prowlarrSyncJob.Type), Priority: jobs.PriorityLow, Payload: []byte("{}")})
}

// arrPullJob pulls from the content *Arr connections whose pull is automatic.
var arrPullJob = jobs.Definition{Name: "Pulling from the *Arrs", Type: "arr.pull", Pool: jobs.PoolMetadata, Mutating: true, MaxAttempts: 1}

// registerArrPullJob wires that pull.
func (p *process) registerArrPullJob(registry *jobs.Registry, executor *jobs.Executor) error {
	if err := registry.Register(arrPullJob); err != nil {
		return err
	}
	executor.Handle(arrPullJob.Type, arrlink.ArrPuller{Sync: p.arrSync(), Logger: p.logger})
	return nil
}

func (p *process) enqueueArrPull(ctx context.Context) (jobs.EnqueueResult, error) {
	return p.queue.Enqueue(ctx, jobs.Request{Type: arrPullJob.Type, ActionKey: string(arrPullJob.Type), Priority: jobs.PriorityLow, Payload: []byte("{}")})
}

// musicBrainzCollections reads collections through the one MusicBrainz provider, so the import lists share its rate limit.
type musicBrainzCollections struct{ provider musicbrainz.Provider }

func (m musicBrainzCollections) CollectionAlbums(ctx context.Context, collectionMBID string) ([]importlist.CollectionAlbum, error) {
	groups, err := m.provider.CollectionReleaseGroups(ctx, musicbrainz.PriorityBackfill, collectionMBID)
	if err != nil {
		return nil, err
	}
	albums := make([]importlist.CollectionAlbum, len(groups))
	for index, group := range groups {
		albums[index] = importlist.CollectionAlbum{MBID: group.MBID, Title: group.Title}
	}
	return albums, nil
}

func (musicBrainzCollections) IsNotFound(err error) bool {
	return errors.Is(err, musicbrainz.ErrNotFound)
}
