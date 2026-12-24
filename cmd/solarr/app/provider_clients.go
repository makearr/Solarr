package app

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/makearr/Solarr/cmd/solarr/adapters/arrlink"
	"github.com/makearr/Solarr/cmd/solarr/adapters/connect"
	"github.com/makearr/Solarr/internal/acquiring/indexer"
	"github.com/makearr/Solarr/internal/acquiring/indexer/flaresolverr"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/importing/arrimport"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/metadata/acoustid"
	"github.com/makearr/Solarr/internal/metadata/anilist"
	"github.com/makearr/Solarr/internal/metadata/animeids"
	"github.com/makearr/Solarr/internal/metadata/mdblist"
	"github.com/makearr/Solarr/internal/metadata/metacache"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
	"github.com/makearr/Solarr/internal/metadata/theaudiodb"
	"github.com/makearr/Solarr/internal/metadata/tvdb"
	"github.com/makearr/Solarr/internal/metadata/wikidata"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/config"
	"github.com/makearr/Solarr/internal/platform/httpx"
	"github.com/makearr/Solarr/internal/platform/remoteimage"
	"github.com/makearr/Solarr/internal/providerdef"
	"github.com/makearr/Solarr/internal/service/importlist"
)

// liveProxyPolicy is ADR-58's egress proxy, read live so every client shares
// one closure and a Network screen change applies with no restart.
func (p *process) liveProxyPolicy() httpx.LiveProxyPolicy {
	return func() httpx.ProxyPolicy {
		network := p.cache.Snapshot().NetworkSettings()
		if !network.ProxyEnabled || network.ProxyURL == "" {
			return httpx.ProxyPolicy{}
		}
		return proxyPolicy(network.ProxyURL, network.ProxyBypass)
	}
}

// errProxyUnusable leaves out the address and the parser's words, as both hold the proxy's password.
var errProxyUnusable = errors.New("the configured egress proxy address cannot be read")

func proxyPolicy(address string, bypass []string) httpx.ProxyPolicy {
	parsed, err := url.Parse(address)
	if err != nil {
		return httpx.ProxyPolicy{Bypass: bypass, Err: errProxyUnusable}
	}
	return httpx.ProxyPolicy{URL: parsed, Bypass: bypass}
}

// metadataLanguage is the language every provider that takes one is asked in, read on each call so a change applies at once.
func (p *process) metadataLanguage() string { return p.cache.Snapshot().MetadataLanguage() }

// wikidataFetcher builds ADR-8's biography lookup with two hosts in two ADR-13 buckets, separate from MusicBrainz's so a Wikidata outage never trips its breaker.
func (p *process) wikidataFetcher() wikidata.Fetcher {
	return wikidata.New(wikidata.Config{
		// The query service answers a batch of a library's series in seconds, but takes a minute when busy.
		WikidataClient:  p.readThrough(providerWikidata, p.providerClient(providerWikidata, nil, httpx.ClientConfig{Timeout: 90 * time.Second}), metacache.ReadThroughConfig{Refused: wikidata.AnswerRefused}),
		WikipediaClient: p.readThrough(providerWikipedia, p.providerClient(providerWikipedia, nil, httpx.ClientConfig{}), metacache.ReadThroughConfig{}),
		Language:        p.metadataLanguage,
	})
}

// wikidataFacts is the process's one cache of what Wikidata says of films and series: refresh sweeps fill it in bulk.
func (p *process) wikidataFacts() *wikidata.Cached {
	p.wikidataOnce.Do(func() {
		p.wikidataShared = wikidata.NewCached(p.wikidataFetcher(), clock.NewSystem(), 6*time.Hour)
	})
	return p.wikidataShared
}

// acoustIDLookup answers the process's one AcoustID client: ADR-29's fingerprint
// rung, on its own ADR-13 bucket at the 3 req/s acoustid.org publishes.
func (p *process) acoustIDLookup() acoustid.Client {
	p.acoustIDOnce.Do(func() {
		p.acoustIDShared = acoustid.New(p.providerClient(acoustid.Name, nil, httpx.ClientConfig{KeepErrorBody: true}), "", p.acoustIDKey, p.acoustIDUserKey)
	})
	return p.acoustIDShared
}

// acoustIDKey opens the stored key per lookup, so entering one in the interface
// takes effect without a restart; unreadable means the rung is off, not broken.
func (p *process) acoustIDKey() string {
	// Switched off, the rung reads as keyless and is skipped, and re-run when switched back on.
	if !*p.cache.Snapshot().MetadataSettings().AcoustID {
		return ""
	}
	key, err := p.cache.AcoustIDAPIKey()
	if err != nil {
		p.logger.Warn("acoustid key could not be opened; the fingerprint rung stays disabled", "error", err)
		return ""
	}
	return string(key)
}

// musicBrainzProvider builds ADR-29's provider on the process's one ADR-13 registry,
// where a failing source counts against only its own bucket.
func (p *process) musicBrainzProvider() musicbrainz.Provider {
	sources := p.config.Metadata.MusicBrainz
	return musicbrainz.New(musicbrainz.Config{
		Sources: p.musicBrainzSources(sources), LiveOrder: p.liveMetadataSourceOrder, LiveBootlegs: p.liveIncludesBootlegOnly,
		Cache: metacache.New(p.metadata).Counting(&p.metadataLookups), Clock: clock.NewSystem(),
		Logger: p.logger, RefreshAfter: sources.RefreshAfter.AsDuration(),
	})
}

// liveMetadataSourceOrder answers the library's configured order on every lookup rather than at construction: the jobs
// hold one Provider for the life of the process, so a captured order would stay stale until a restart.
func (p *process) liveMetadataSourceOrder(library int64) []string {
	return p.cache.Snapshot().MusicSourceOrder(library)
}

// liveIncludesBootlegOnly answers the library's switch on every discography lookup, like liveMetadataSourceOrder.
func (p *process) liveIncludesBootlegOnly(library int64) bool {
	return p.cache.Snapshot().IncludesBootlegOnly(library)
}

// musicBrainzSources builds every source config.yml enables. Which of them are
// tried, and in what order, is liveMetadataSourceOrder's job -- this only
// decides what exists to choose from.
func (p *process) musicBrainzSources(sources config.MusicBrainzConfig) []musicbrainz.Source {
	var ordered []musicbrainz.Source
	if sources.BrainzMashEnabled {
		client := p.providerClient(musicbrainz.BrainzMashName, nil, httpx.ClientConfig{
			LiveUserAgent: func() string { return p.cache.Snapshot().MetadataSettings().BrainzMashUserAgent },
		})
		ordered = append(ordered, musicbrainz.NewBrainzMash(client, sources.BrainzMashBaseURL))
	}
	if sources.ProxyEnabled {
		proxy := p.providerClient(musicbrainz.ProxyName, nil, httpx.ClientConfig{})
		ordered = append(ordered, musicbrainz.NewProxy(proxy, sources.ProxyBaseURL))
	}
	direct := p.providerClient(musicbrainz.DirectName, nil, httpx.ClientConfig{})
	return append(ordered, musicbrainz.NewDirect(direct, sources.BaseURL))
}

// arrRequestTimeout is long because a Whisparr scene list is one response of over a hundred megabytes.
const arrRequestTimeout = 20 * time.Minute

// arrClientFactory builds arrlink.LidarrClientFactory: one gentle bucket per *Arr host (2 req/s), since the far end is someone's busy server.
// The guard allows baseURL's host: an admin-entered, persisted *Arr connection is the LAN opt-out httpx.Guard allows (ADR-52), unlike an attacker-controlled URL.
func (p *process) arrClientFactory() arrlink.LidarrClientFactory {
	return func(baseURL, apiKey string) arrimport.LidarrClient {
		client := p.providerClient(providerArrPrefix+arrHost(baseURL), connectionGuard(baseURL), httpx.ClientConfig{Timeout: arrRequestTimeout})
		return arrimport.NewLidarrClient(client, baseURL, apiKey)
	}
}

// arrProbeClientFactory builds arrlink.ProbeClientFactory: a two-second client per candidate address, its host allowed by the guard
// because the setup assistant's list of usual names and ports is fixed in code, and the probes are an administrator's.
func (p *process) arrProbeClientFactory() arrlink.ProbeClientFactory {
	return func(baseURL string) *httpx.Client {
		return p.providerClient(providerArrPrefix+"discover:"+arrHost(baseURL), connectionGuard(baseURL), httpx.ClientConfig{Timeout: 2 * time.Second})
	}
}

// arrHost names an instance's bucket; an unparsable address shares one bucket rather than failing the call.
func arrHost(baseURL string) string {
	parsed, err := url.Parse(baseURL)
	if err != nil || parsed.Host == "" {
		return "unknown"
	}
	return parsed.Host
}

// listProwlarr reads a Prowlarr's indexer list; the guard admits Prowlarr's own host, as for an indexer.
func (p *process) listProwlarr(ctx context.Context, baseURL, apiKey string) ([]indexer.ProwlarrIndexer, error) {
	client := p.providerClient(providerProwlarr, connectionGuard(baseURL), httpx.ClientConfig{Timeout: 30 * time.Second})
	return indexer.ListProwlarr(ctx, client, baseURL, apiKey)
}

// listProwlarrProxies reads a Prowlarr's indexer proxies, as listProwlarr reads its indexers.
func (p *process) listProwlarrProxies(ctx context.Context, baseURL, apiKey string) ([]indexer.ProwlarrProxy, error) {
	client := p.providerClient(providerProwlarr, connectionGuard(baseURL), httpx.ClientConfig{Timeout: 30 * time.Second})
	return indexer.ListProwlarrProxies(ctx, client, baseURL, apiKey)
}

// indexerLiveProxyPolicy resolves ADR-47's per-indexer egress proxy, falling back to ADR-58's global one; the SSRF guard is unaffected since Proxy only picks the tunnel, not the checked host.
func (p *process) indexerLiveProxyPolicy(egress settings.IndexerEgress) httpx.LiveProxyPolicy {
	if egress.ProxyURL == "" {
		return p.liveProxyPolicy()
	}
	policy := proxyPolicy(egress.ProxyURL, nil)
	return func() httpx.ProxyPolicy { return policy }
}

// indexerClientFactory builds adapters.IndexerClientFactory with one rate-limit/breaker bucket per indexer id (ADR-37), created lazily by the registries, so parallel searches never burst one provider.
func (p *process) indexerClientFactory() connect.IndexerHTTPFactory {
	return func(indexerID int64, baseURL string, egress settings.IndexerEgress) *httpx.Client {
		guard := connectionGuard(baseURL)
		config := httpx.ClientConfig{
			Proxy: p.indexerLiveProxyPolicy(egress), Jar: p.indexerJar(indexerID),
			// A 200 that says "request limit reached", or that the key is refused, is a failure to back off from; a limit also slows the pace.
			AnswerFailed: func(start []byte) bool {
				limited := indexer.LimitReached(start)
				if limited && p.indexerPacing != nil {
					p.indexerPacing.limitHit(indexerID)
				}
				return limited || indexer.AccountRefused(start)
			},
		}
		name := providerIndexerPrefix + strconv.FormatInt(indexerID, 10)
		if egress.FlareSolverrURL != "" {
			config.Transport = p.transports.For(name, strings.Join([]string{baseURL, egress.ProxyURL, egress.FlareSolverrURL}, "|"), func() httpx.PooledTransport {
				return p.flareSolverrTransport(guard, egress.FlareSolverrURL, config.Proxy)
			})
		} else {
			config.Transport = p.pooledTransport(name, baseURL, egress.ProxyURL, guard, config.Proxy)
		}
		return p.providerClient(name, guard, config)
	}
}

// flareSolverrTransport reaches the site direct and FlareSolverr (whose own host the guard allows) when a challenge stops it.
func (p *process) flareSolverrTransport(site *httpx.Guard, solverURL string, proxy httpx.LiveProxyPolicy) httpx.PooledTransport {
	return &flaresolverr.Transport{
		Direct: httpx.NewTransport(site, proxy), Solver: httpx.NewTransport(connectionGuard(solverURL), nil), SolverURL: solverURL,
		CheckDestination: site.CheckDestination,
	}
}

// allowancePerHour is the owner's stated limit, else the one the tracker's own rules set.
func allowancePerHour(found settings.Indexer) int64 {
	if stated := found.QueriesPerHour(); stated > 0 {
		return stated
	}
	return indexer.DefaultQueriesPerHour(found.Impl)
}

// indexerDriver builds one configured indexer on its implementation; known is false for one Solarr has none of.
func (p *process) indexerDriver(ctx context.Context, found settings.Indexer, apiKey string) (indexer.Driver, bool) {
	if p.indexerPacing != nil {
		p.indexerPacing.setLimit(found.ID, allowancePerHour(found))
	}
	deps := connect.IndexerDeps{HTTP: p.indexerClientFactory()(found.ID, found.BaseURL, p.cache.ResolveEgress(ctx, found)), Clock: clock.NewSystem(), Specs: p.specs, Peers: &p.peers}
	if p.indexerPacing != nil && found.Impl == indexer.ImplSpec {
		if one, ok := p.specs.Specs().Get(found.Definition()); ok {
			p.indexerPacing.setFloor(found.ID, time.Duration(one.RequestDelay*float64(time.Second)))
		}
	}
	if p.indexerPacing != nil && found.Impl != indexer.ImplSpec && p.definitions != nil {
		p.indexerPacing.setFloor(found.ID, descriptorRequestDelay(p.definitions.Catalog(), found.Impl))
	}
	return connect.NewIndexer(found.Impl, deps, indexer.Connection{BaseURL: found.BaseURL, APIKey: apiKey, Definition: found.Definition()})
}

// descriptorRequestDelay is the gap a custom descriptor of a compiled indexer kind asks between requests; none or a bad value is zero.
func descriptorRequestDelay(catalog *providerdef.Catalog, impl string) time.Duration {
	delay, err := time.ParseDuration(catalog.Tuning(providerdef.KindIndexer, descriptorKey(impl)).RequestDelay)
	if err != nil || delay < 0 {
		return 0
	}
	return delay
}

// downloaderClientFactory builds connect.DownloaderHTTPFactory with one gentle bucket per connection id, since a downloader is polled, and the global egress proxy applies (ADR-47 is indexer-specific).
func (p *process) downloaderClientFactory() connect.DownloaderHTTPFactory {
	return func(downloaderID int64, baseURL string) *httpx.Client {
		name, guard, proxy := providerDownloaderPrefix+strconv.FormatInt(downloaderID, 10), connectionGuard(baseURL), p.liveProxyPolicy()
		return p.providerClient(name, guard, httpx.ClientConfig{Proxy: proxy, Transport: p.pooledTransport(name, baseURL, "", guard, proxy)})
	}
}

// pooledTransport is the connection's transport, kept between calls: the address and the connection's own proxy are
// what it captures, so a change of either builds a new one.
func (p *process) pooledTransport(name, baseURL, proxyURL string, guard *httpx.Guard, proxy httpx.LiveProxyPolicy) httpx.PooledTransport {
	return p.transports.For(name, baseURL+"|"+proxyURL, func() httpx.PooledTransport { return httpx.NewTransport(guard, proxy) })
}

// connectionGuard is the SSRF guard for a connection an administrator configured: its own host may
// be on the LAN (Prowlarr, SABnzbd, Lidarr usually are), every other destination -- a redirect
// included -- is still classified. The *Arr sync needed this first; indexers and clients never had it.
func connectionGuard(baseURL string) *httpx.Guard {
	var allowedHosts []string
	if parsed, err := url.Parse(baseURL); err == nil && parsed.Hostname() != "" {
		allowedHosts = []string{parsed.Hostname()}
	}
	return httpx.NewGuard(nil, nil, allowedHosts)
}

// publicIPClient is the one outbound client the process builds for itself. Every
// other client belongs to a provider and is built where that provider is
// configured (ADR-13).
func (p *process) publicIPClient() *httpx.Client {
	return p.providerClient(providerPublicIP, nil, httpx.ClientConfig{Timeout: 10 * time.Second})
}

// theAudioDB is TheAudioDB's client, on its own rate bucket, with the own key when one is stored.
func (p *process) theAudioDB() theaudiodb.Client {
	client := p.providerClient(providerTheAudioDB, nil, httpx.ClientConfig{})
	return theaudiodb.New(client, func() string {
		if key, err := p.cache.TheAudioDBAPIKey(); err == nil && key != "" {
			return key.Reveal()
		}
		return theaudiodb.PublicKey
	})
}

// theAudioDBCover answers a release group's cover from TheAudioDB, in the artwork job's terms.
func theAudioDBCover(client theaudiodb.Client) func(ctx context.Context, releaseGroupMBID string) (string, error) {
	return func(ctx context.Context, releaseGroupMBID string) (string, error) {
		cover, err := client.AlbumCover(ctx, releaseGroupMBID)
		if errors.Is(err, theaudiodb.ErrNotFound) {
			return "", musicbrainz.ErrNoCoverArt
		}
		return cover, err
	}
}

// tvdbClient is the process's one TheTVDB client, made with the TV service.
func (p *process) tvdbClient() tvdb.Client {
	p.tvService()
	return p.tvdbShared
}

// providerKey answers, on every call, the owner's key for a provider: a key stored later is used without a restart.
func (p *process) providerKey(provider string) func() string {
	return func() string {
		key, err := p.cache.ProviderKey(provider)
		if err != nil {
			p.logger.Warn("provider key could not be opened", "provider", provider, "error", err)
			return ""
		}
		return string(key)
	}
}

// tmdbCredential is the user's own TMDB key, empty until they store one.
func (p *process) tmdbCredential() string {
	key, err := p.cache.TMDBAPIKey()
	if err != nil {
		p.logger.Warn("tmdb key could not be opened; TMDB stays off", "error", err)
		return ""
	}
	return string(key)
}

// tvdbKey is the user's own TheTVDB key, else Solarr's built-in project key.
func (p *process) tvdbKey() string {
	if key, err := p.cache.TVDBAPIKey(); err == nil && key != "" {
		return string(key)
	}
	return tvdb.ProjectKey
}

// remoteImages is the provider picture cache, on its own rate bucket so a wall of posters cannot starve the metadata calls.
func (p *process) remoteImages() *remoteimage.Cache {
	client := p.providerClient(providerImages, nil, httpx.ClientConfig{})
	return &remoteimage.Cache{Crops: p.imageCrops(), HTTP: client, FS: p.fsys, Dir: p.imagesDir(), CoverDir: p.config.Paths.MediaCoverDir, Clock: clock.NewSystem(), Hosts: remoteimage.DefaultHosts, Held: library.NewHeldPictures(p.library), Local: localImages{p: p}, Lookups: &p.imageLookups}
}

// imageCrops is where the part of a picture to show is kept; the music covers are made again through the picker.
func (p *process) imageCrops() imageCrops {
	return imageCrops{Store: library.NewImageCrops(p.library), Clock: clock.NewSystem()}
}

// fullImageCrops is imageCrops with the pictures it remakes: the provider cache and music's covers.
func (p *process) fullImageCrops() imageCrops {
	crops := p.imageCrops()
	crops.Images, crops.Music = p.remoteImages(), p.musicPictures()
	works := library.NewWorks(p.library)
	crops.Embedded = func(ctx context.Context, workID int64) (media.EmbeddedPicturing, bool) {
		mediaType, err := works.MediaTypeOf(ctx, workID)
		if err != nil {
			return nil, false
		}
		return media.Capability[media.EmbeddedPicturing](p.media, media.Key(mediaType))
	}
	return crops
}

// backfillImages is the picture cache for background fills: one start per two bucket intervals across all of them,
// which is half the image bucket's rate, so a viewer's wall of pictures is never starved by a fill.
func (p *process) backfillImages() *remoteimage.Backfill {
	p.backfillOnce.Do(func() {
		p.backfill = &remoteimage.Backfill{Cache: p.remoteImages(), GapFor: backgroundImageGap, Clock: clock.NewSystem()}
	})
	return p.backfill
}

// aniListClient is the process's one AniList client, built with the TV providers it shares a bucket with.
func (p *process) aniListClient() anilist.Client {
	p.tvService()
	return p.anilistShared
}

// stashServers are the stash-box clients an import list reads favourites from, by provider name.
func (p *process) stashServers() map[string]importlist.StashServer {
	servers := map[string]importlist.StashServer{}
	for name, server := range p.adultService().Servers {
		if listed, ok := server.(importlist.StashServer); ok {
			servers[name] = listed
		}
	}
	return servers
}

// mdblistLists is MDBList on the bucket the movie ratings use, for import lists.
func (p *process) mdblistLists() mdblist.Client {
	return mdblist.New(p.providerClient(providerMDBList, nil, httpx.ClientConfig{}), p.providerKey(settings.MovieSourceMDBList))
}

// indexerJar is the cookie jar of one indexer, kept for the life of the process so a sign-in outlasts a search; an
// indexer not saved yet (id 0) gets a fresh one.
func (p *process) indexerJar(indexerID int64) http.CookieJar {
	fresh, err := cookiejar.New(nil)
	if err != nil {
		return nil
	}
	if indexerID == 0 {
		return fresh
	}
	kept, _ := p.indexerJars.LoadOrStore(indexerID, fresh)
	return kept.(http.CookieJar)
}

// animeIDs is the Fribb id map as the TV service asks it, only while the provider is switched on; a failed read answers no ids.
func (p *process) animeIDs() func(ctx context.Context, tvdb int64) (anidb, mal, anilist []int64) {
	idMap := animeids.New(p.providerClient(providerAnimeIDs, nil, httpx.ClientConfig{}), clock.NewSystem())
	return func(ctx context.Context, tvdb int64) ([]int64, []int64, []int64) {
		if !p.cache.Snapshot().ProviderEnabled(settings.SourceAnimeIDs) {
			return nil, nil, nil
		}
		links, _, err := idMap.ByTVDB(ctx, tvdb)
		if err != nil {
			p.logger.Warn("anime id map", slog.Any("error", err))
		}
		return links.AniDB, links.MAL, links.AniList
	}
}

// hostImageIntervals are the image hosts that allow fewer requests than the image bucket: the Cover Art Archive asks for about one a second.
var hostImageIntervals = map[string]time.Duration{"coverartarchive.org": time.Second, "archive.org": time.Second}

// backgroundImageGap is half of a host's request rate: twice the least time it allows between two requests.
func backgroundImageGap(host string) time.Duration {
	for known, interval := range hostImageIntervals {
		if host == known || strings.HasSuffix(host, "."+known) {
			return 2 * interval
		}
	}
	return 2 * imageMinInterval
}

func (p *process) acoustIDUserKey() string {
	key, err := p.cache.AcoustIDUserKey()
	if err != nil {
		p.logger.Warn("acoustid user key could not be opened; lookups go without it", "error", err)
		return ""
	}
	return string(key)
}
