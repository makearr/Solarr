package app

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/makearr/Solarr/cmd/solarr/adapters/connect"
	"github.com/makearr/Solarr/internal/acquiring/dispatch"
	"github.com/makearr/Solarr/internal/acquiring/indexer"
	"github.com/makearr/Solarr/internal/acquiring/judge"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/statistics"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// indexerConns are the indexers a music search asks, in the categories stored for music when an indexer has some.
func (p *process) indexerConns(ctx context.Context) ([]judge.Conn, error) {
	return p.resolveConns(ctx, indexer.RootMusic, "music", "music-search", settings.Indexer.StoredMusicCategories)
}

// unreadableReason is what a search reports for an indexer whose capabilities could not be read; empty when they could.
func unreadableReason(unreadable bool) string {
	if !unreadable {
		return ""
	}
	return "not searched: its capabilities could not be read, so no category is known"
}

// searchConns are the indexers that list a category of the media type rooted at root, searched in wanted (their own
// categories for the type when nil) with the parameters their caps list for capsSearch under function.
func (p *process) searchConns(ctx context.Context, root int, wanted []int, function, capsSearch string) ([]judge.Conn, error) {
	conns, err := p.resolveConns(ctx, root, function, capsSearch, nil)
	if wanted != nil {
		for index := range conns {
			conns[index].Categories = slices.Clone(wanted)
		}
	}
	return conns, err
}

// resolveConns resolves every enabled indexer connection fresh (ask, don't cache), so an added or disabled indexer takes
// effect on the next search. The categories stored for an indexer, when there are any, go before those its caps list.
func (p *process) resolveConns(ctx context.Context, root int, function, capsSearch string, stored func(settings.Indexer) []int) ([]judge.Conn, error) {
	if p.solarrMode().SearchesStopped() {
		return nil, nil
	}
	configured, err := p.cache.Indexers(ctx)
	if err != nil {
		return nil, err
	}
	conns := make([]judge.Conn, 0, len(configured))
	for _, found := range configured {
		if !found.Enabled {
			continue
		}
		apiKey, err := p.cache.DecryptedIndexerAPIKey(ctx, found.ID)
		if err != nil {
			// One unreadable key (an encryption key changed) must not stop the searches of every other indexer.
			p.logger.Warn("indexer skipped: its API key cannot be read", slog.Int64("indexer_id", found.ID), slog.Any("error", err))
			continue
		}
		client, known := p.indexerDriver(ctx, found, apiKey.Reveal())
		if !known {
			continue
		}
		var categories []int
		if stored != nil {
			categories = stored(found)
		}
		var unreadable bool
		if len(categories) == 0 {
			var ask bool
			if categories, ask, unreadable = p.categoriesFor(ctx, found, client, root); !ask && !unreadable {
				continue
			}
		}
		conn := judge.Conn{
			ID: found.ID, Name: found.Name, Impl: found.Impl, Priority: found.Priority, Client: client,
			Categories: categories, Unreadable: unreadableReason(unreadable), Counted: p.countIndexerUse(found.ID),
			Seal: func(link string) string { return indexer.SealLink(link, apiKey.Reveal()) },
		}
		if p.indexerCaps != nil {
			p.applyCaps(ctx, &conn, found, client, function, capsSearch)
		}
		conns = append(conns, conn)
	}
	return conns, nil
}

// countIndexerUse records what one search asked an indexer, for the indexer page.
func (p *process) countIndexerUse(indexerID int64) func(queries, results int) {
	if p.statistics == nil {
		return nil
	}
	return func(queries, results int) {
		use := statistics.IndexerUse{Queries: int64(queries), Results: int64(results)}
		// The search's own context may be at its deadline, and the count is still true.
		if err := statistics.NewRollup(p.statistics).AddIndexerUse(context.Background(), indexerID, use, clock.NewSystem().Now()); err != nil {
			p.logger.Debug("indexer use not counted", slog.Int64("indexer_id", indexerID), slog.Any("error", err))
		}
	}
}

// applyCaps tells a connection what its indexer's caps say about one search function.
func (p *process) applyCaps(ctx context.Context, conn *judge.Conn, found settings.Indexer, client indexer.Driver, function, capsSearch string) {
	params, missing := p.indexerCaps.searchParams(ctx, found.ID, found.BaseURL, client, capsSearch)
	if params != nil {
		conn.Params = map[string][]string{function: params}
	}
	if missing {
		conn.Lacks = []string{function}
	}
}

// blocklistStore is the blocklist every search and candidate list reads.
func (p *process) blocklistStore() *library.BlocklistStore {
	store := library.NewBlocklistStore(p.library)
	return &store
}

// downloaderConnsFor resolves every enabled downloader connection fresh, the same "ask, don't cache" discipline
// indexerConns follows, with the client category a media type's downloads are sent under. A downloader serves the
// protocol its row names; one with an impl Solarr has no client for is skipped.
func (p *process) downloaderConnsFor(ctx context.Context, mediaType string) ([]dispatch.DownloaderConn, error) {
	configured, err := p.cache.Downloaders(ctx)
	if err != nil {
		return nil, err
	}
	factory := p.downloaderClientFactory()

	conns := make([]dispatch.DownloaderConn, 0, len(configured))
	for _, downloader := range configured {
		if !downloader.Enabled {
			continue
		}
		credentials, err := p.cache.DecryptedDownloaderCredentials(ctx, downloader.ID)
		if err != nil {
			// One unreadable credential (an encryption key changed) must not stop every other client.
			p.logger.Warn("download client skipped: its credentials cannot be read", slog.Int64("downloader_id", downloader.ID), slog.Any("error", err))
			continue
		}
		client, known := connect.NewDownloadClient(downloader.Impl,
			connect.DownloadClientDeps{HTTP: factory(downloader.ID, downloader.BaseURL), FS: p.fsys, Clock: clock.NewSystem(), Blackholes: &p.blackholes, Peers: &p.peers},
			connect.DownloadConnection(downloader.BaseURL, credentials.Reveal(), downloader.Options()))
		if !known {
			continue
		}
		conns = append(conns, dispatch.DownloaderConn{
			ID: downloader.ID, Protocol: downloader.Protocol, Category: downloader.Options().CategoryFor(mediaType),
			MaxQueued: downloader.Options().MaxQueuedDownloads(), Priority: downloader.Options().PriorityRank(),
			AlwaysSendUser: downloader.Options().SendsUserGrabs(),
			AlwaysSendRSS:  downloader.Options().SendsRSSGrabs(),
			Client:         client,
		})
	}
	return conns, nil
}

// dispatchFor is the dispatch of one media type: the same stores, its own client category.
func (p *process) dispatchFor(mediaType string) dispatch.Dispatch {
	ready := library.NewReadyQueue(p.library)
	blocklist := library.NewBlocklistStore(p.library)
	return dispatch.Dispatch{
		MediaType: mediaType,
		// Read per send: a module wires its own dispatch before the registry of them exists.
		Payload:    func() dispatch.PayloadRules { return p.payloadRules(mediaType) },
		Candidates: statistics.NewCandidates(p.statistics), Acquisitions: library.NewAcquisitions(p.library),
		Desired: library.NewDesired(p.library),
		Downloaders: func(ctx context.Context) ([]dispatch.DownloaderConn, error) {
			return p.downloaderConnsFor(ctx, mediaType)
		},
		BoundClient: p.boundClient, DownloadRoom: p.downloadRoom,
		Fetch: p.fetchRelease, History: p.recordDownloadHistory, Ready: &ready, Blocklist: &blocklist,
		ReadyLimit: func() int64 { return p.cache.Snapshot().ReadyQueueLimit() }, Admits: p.ratingAdmits,
		Upgrades: func(categoryID int64) (time.Duration, int64, time.Duration) {
			held := judge.UpgradeHysteresis(p.cache.Snapshot(), categoryID)
			return held.MinFileAge, held.MaxPerWindow, held.Window
		},
		Paused: func() bool { return p.solarrMode().DownloadsPaused() }, Locks: &p.sendLocks,
		Peers: peerHunt{p: p},
	}
}

// downloadRoom is the most free space on any download folder, remote paths as mapped. Which client a release goes
// to is not yet known, so only a grab no folder has room for is held.
func (p *process) downloadRoom(ctx context.Context) (free int64, measured bool) {
	folders, err := p.pollDownloadFolders(ctx)
	if err != nil {
		p.logger.Warn("could not list the download folders for their free space", "error", err)
		return 0, false
	}
	return mostFree(p.fsys, folders)
}

// mostFree is the largest free space among the folders that can be measured.
func mostFree(fsys fsx.FS, folders []string) (free int64, measured bool) {
	for _, folder := range folders {
		if _, room, err := fsys.DiskUsage(folder); err == nil && (!measured || room > free) {
			free, measured = room, true
		}
	}
	return free, measured
}

// payloadRules is what the media type refuses in a release's file list.
func (p *process) payloadRules(mediaType string) dispatch.PayloadRules {
	for _, descriptor := range p.media.Descriptors() {
		if string(descriptor.Key) == mediaType {
			return dispatch.PayloadRules{Refused: descriptor.RefusedPayload, LossyOnly: descriptor.LossyAudio}
		}
	}
	return dispatch.PayloadRules{}
}

// boundClient is the download client an indexer's releases are bound to, 0 for none.
func (p *process) boundClient(ctx context.Context, indexerID int64) int64 {
	found, err := p.cache.GetIndexer(ctx, indexerID)
	if err != nil || found.DownloadClientID() == nil {
		return 0
	}
	return *found.DownloadClientID()
}

// fetchRelease downloads a release's NZB or torrent through the indexer that listed it, disabled or not:
// the release was chosen while it was enabled.
func (p *process) fetchRelease(ctx context.Context, indexerID int64, link string) ([]byte, error) {
	if strings.HasPrefix(link, "magnet:") {
		return []byte(link), nil // nothing to fetch: the client takes the link itself
	}
	configured, err := p.cache.Indexers(ctx)
	if err != nil {
		return nil, err
	}
	for _, found := range configured {
		if found.ID != indexerID {
			continue
		}
		apiKey, err := p.cache.DecryptedIndexerAPIKey(ctx, found.ID)
		if err != nil {
			return nil, err
		}
		client, known := p.indexerDriver(ctx, found, apiKey.Reveal())
		if !known {
			return nil, fmt.Errorf("indexer %d is a kind Solarr has no implementation of", indexerID)
		}
		return client.Fetch(ctx, indexer.UnsealLink(link, apiKey.Reveal()))
	}
	return nil, fmt.Errorf("indexer %d is no longer configured", indexerID)
}
