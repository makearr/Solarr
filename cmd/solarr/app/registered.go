package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/makearr/Solarr/cmd/solarr/adapters"
	"github.com/makearr/Solarr/cmd/solarr/adapters/arrlink"
	"github.com/makearr/Solarr/cmd/solarr/adapters/persons"
	"github.com/makearr/Solarr/cmd/solarr/adapters/settingsview"
	"github.com/makearr/Solarr/cmd/solarr/adapters/storage"
	"github.com/makearr/Solarr/cmd/solarr/adapters/workcatalog"
	"github.com/makearr/Solarr/internal/acquiring/dispatch"
	"github.com/makearr/Solarr/internal/acquiring/plan"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/statistics"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/adult"
	"github.com/makearr/Solarr/internal/media/adultfeeds"
	"github.com/makearr/Solarr/internal/media/anifeeds"
	"github.com/makearr/Solarr/internal/media/audiblefeeds"
	"github.com/makearr/Solarr/internal/media/book"
	"github.com/makearr/Solarr/internal/media/comic"
	"github.com/makearr/Solarr/internal/media/deezerfeeds"
	"github.com/makearr/Solarr/internal/media/hcfeeds"
	"github.com/makearr/Solarr/internal/media/housekeeping"
	"github.com/makearr/Solarr/internal/media/knownfor"
	"github.com/makearr/Solarr/internal/media/lastfmfeeds"
	"github.com/makearr/Solarr/internal/media/lbfeeds"
	"github.com/makearr/Solarr/internal/media/mangafeeds"
	"github.com/makearr/Solarr/internal/media/movie"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/media/olfeeds"
	"github.com/makearr/Solarr/internal/media/tmdbfeeds"
	"github.com/makearr/Solarr/internal/media/tv"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/metadata/anilist"
	"github.com/makearr/Solarr/internal/metadata/audible"
	"github.com/makearr/Solarr/internal/metadata/comicvine"
	"github.com/makearr/Solarr/internal/metadata/deezer"
	"github.com/makearr/Solarr/internal/metadata/gcd"
	"github.com/makearr/Solarr/internal/metadata/hardcover"
	"github.com/makearr/Solarr/internal/metadata/lastfm"
	"github.com/makearr/Solarr/internal/metadata/listenbrainz"
	"github.com/makearr/Solarr/internal/metadata/mangadex"
	"github.com/makearr/Solarr/internal/metadata/mangaupdates"
	"github.com/makearr/Solarr/internal/metadata/metacache"
	"github.com/makearr/Solarr/internal/metadata/metron"
	"github.com/makearr/Solarr/internal/metadata/openlibrary"
	"github.com/makearr/Solarr/internal/metadata/tmdb"
	"github.com/makearr/Solarr/internal/moving/renamejob"
	"github.com/makearr/Solarr/internal/moving/sidecar"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/httpx"
	"github.com/makearr/Solarr/internal/scanning/scan"
	"github.com/makearr/Solarr/internal/service/follow"
)

// registerMedia builds the one list of media types in the binary, each wired to what it needs from the process.
// A new type is one more module here; nothing else in this package names a type's scan.
func (p *process) registerMedia() error {
	modules := []media.Module{p.musicModule(), p.tvModule(), p.movieModule(), p.adultModule(), p.comicModule()}
	for _, format := range book.Formats {
		modules = append(modules, p.bookModule(format))
	}
	registry, err := media.NewRegistry(append(modules, p.extraMedia...)...)
	if err != nil {
		return err
	}
	p.media = registry
	registry.TrackHealth(clock.NewSystem())
	for _, descriptor := range registry.Descriptors() {
		if declared, ok := media.Capability[media.LibrarySettings](registry, descriptor.Key); ok {
			settings.RegisterLibrarySettings(declared.LibrarySettings()...)
		}
	}
	if err := p.registerTypeFacts(context.Background()); err != nil {
		return err
	}
	if err := p.recordPlacedByPart(context.Background()); err != nil {
		return err
	}
	p.cache.EnableNamingValidation(storage.NamingValidator(registry))
	p.cache.EnableDownloadUsage(library.NewAcquisitions(p.library))
	p.cache.EnableLibraryUsage(library.NewUsage(p.library))
	return nil
}

// musicModule wires music's sweep: its consumer, the audio files it reads and its housekeeping.
func (p *process) musicModule() music.Module {
	physical := library.NewPhysical(p.library)
	provider := p.musicBrainzProvider()
	desired := library.NewDesired(p.library)
	people := library.NewPeople(p.library)
	attempts := library.NewAttempts(p.library)
	consumer := music.NewConsumer(music.ConsumerConfig{
		FS:           p.fsys,
		Physical:     physical,
		Identity:     library.NewIdentity(p.library),
		Unidentified: library.NewUnidentified(p.library),
		Attempts:     &attempts,
		Matcher: music.NewMatcher(music.MatcherConfig{
			Search: provider, Servers: musicServerAsker{asker: p.localMetadata()}, Albums: provider,
			Fingerprints: p.tool, AcoustID: p.acoustIDLookup(), Tracks: provider, Logger: p.logger,
			// One identification threshold for scan and import (2026-09-24).
			Threshold: p.acceptThreshold, Categories: settingsview.Categories{Cache: p.cache},
		}),
		Videos:     provider,
		Clock:      clock.NewSystem(),
		Logger:     p.logger,
		Desired:    &desired,
		People:     &people,
		Categories: settingsview.Categories{Cache: p.cache},
		// The user's own default when they haven't configured one for the
		// category yet -- ensureDefaultQualityProfile seeded it at startup.
		DefaultProfileID: p.defaultQualityProfileID,
		OtherTypes:       p.otherTypeReadings,
	})
	rename := music.RenameConfig{Works: library.NewWorks(p.library)}
	feed := music.Feed{
		Grab: p.musicGrab(), Indexers: p.indexerConns, WantedByArtist: library.NewHunt(p.library).WantedAlbumsByArtist, Logger: p.logger,
	}
	check := music.CutoffJob{
		Desired: library.NewDesired(p.library), Settings: p.cache, Recycle: p.recycleSuperseded,
		Clock: clock.NewSystem(), Logger: p.logger,
	}
	lidarrListing := &arrlink.LidarrListing{Cache: p.cache, Lidarr: p.arrClientFactory(), Clock: clock.NewSystem(), Logger: p.logger}
	following := music.Following{
		Listed: lidarrListing.AlbumsOf,
		People: people, Organisations: library.NewOrganisations(p.library), Identity: library.NewIdentity(p.library), Desired: &desired,
		Categories:  settingsview.Categories{Cache: p.cache},
		Discography: provider, Videos: provider, DefaultProfileID: p.defaultQualityProfileID, Clock: clock.NewSystem(),
		VideoProfile: func(settings.Category) int64 { return music.VideoProfileFor(p.cache.Snapshot()) },
		Search: func(ctx context.Context, categoryID, personID int64) error {
			_, err := music.EnqueueSearchArtist(ctx, p.queue, jobs.PriorityLow, categoryID, personID)
			return err
		},
	}
	searching := music.Searching{Acquire: p.musicGrab(), Indexers: p.indexerConns, Clock: clock.NewSystem()}
	refresh := func(ctx context.Context, workID int64) (bool, error) {
		result, err := music.EnqueueRefreshAlbum(ctx, p.queue, workID)
		return result.Duplicate, err
	}
	passes := media.Passes{
		WorksPass: p.enrichmentPass,
		PeoplePass: func(ctx context.Context, _ bool) (bool, error) {
			result, err := p.queue.Enqueue(ctx, jobs.Request{
				Type: music.RefreshArtistsJobType, ActionKey: string(music.RefreshArtistsJobType), Priority: jobs.PriorityLow, Payload: []byte("{}"),
			})
			return result.Duplicate, err
		},
		PicturesPass: p.artworkPass,
	}
	realign := func(ctx context.Context, workID int64) error {
		return music.AlignClaimedFiles(ctx, &desired, clock.NewSystem(), workID)
	}
	return music.Module{Identifying: p.musicImporter(), Feeds: p.musicFeeds(), AcoustIDConfigured: func() bool { return p.cache.Snapshot().AcoustIDConfigured() }, Registrations: p.musicJobs(), Realign: realign, Files: p.musicFiles(), Passes: passes, Feed: feed, CutoffJob: check, Following: following, Searching: searching, Rename: &rename, Sweep: scan.Sweep{
		Consumer: consumer,
		Include:  music.IsMusicFile,
		Housekeeping: music.NewHousekeeping(music.HousekeepingConfig{
			FS: p.fsys, Categories: settingsview.Categories{Cache: p.cache}, Roots: settingsview.DrainRoots{Cache: p.cache},
			Affinity: p.cache, Desired: &desired, Subscriptions: library.NewSubscriptions(p.library),
			People: library.NewPeople(p.library), GroupID: lookupGroupID,
		}),
		// Enrichment follows at once, not at the next hourly run: a new library had no tracklists,
		// photos or Wanted for up to an hour (found 2026-09-28).
		OnSwept: func(ctx context.Context) { p.afterSweep(ctx); _, _ = p.enrichmentPass(ctx, false) },
	},
		Wiring: media.Wiring{Hunt: p.musicHunt, Refresh: refresh, Adder: p.musicAdder(), Pictures: p.musicPictures()},
	}
}

// tvModule wires TV's sweep; its waiting files are identified again by the shared identify-retry task.
func (p *process) tvModule() tv.Module {
	consumer := tv.NewConsumer(tv.ConsumerConfig{
		OtherTypes:    p.otherTypeReadings,
		ParallelFiles: func() int { return p.cache.Snapshot().VideoParallelFiles() },
		FS:            p.fsys, Physical: library.NewPhysical(p.library), Unidentified: library.NewUnidentified(p.library),
		Service: p.tvService(), Clock: clock.NewSystem(), Logger: p.logger,
		Categories: settingsview.Categories{Cache: p.cache}, Matcher: p.tvMatcher(), SharedFiles: p.enqueueSharedFiles,
	})
	return tv.Module{Identifying: p.tvMatcher(), Feeds: p.tmdbFeeds(tmdb.MediaTV), Registrations: p.tvJobs(), SourcesPaused: p.tvSourcesPaused, SceneNumberingDown: p.sceneNumberingDown, TMDBConfigured: func() bool { return p.cache.Snapshot().TMDBConfigured() },
		Sweep: scan.Sweep{
			Consumer: consumer, Include: tv.IsVideo, Claim: tv.ClaimOf(clock.NewSystem()),
			OnSwept: p.afterSweep,
			Housekeeping: housekeeping.Sweep{
				Categories: settingsview.Categories{Cache: p.cache}, Desired: library.NewDesired(p.library),
				Grain: tv.Module{}.Descriptor().WantedGrain, FS: p.fsys, Logger: p.logger,
			},
		},
		Rename:   &tv.RenameConfig{Series: library.NewSeriesReader(p.library), Clock: clock.NewSystem()},
		Renumber: p.seriesCatalog(),
		Files:    p.unidentifiedTV(),
		Passes: media.Passes{
			WorksPass: func(ctx context.Context, _ bool) (bool, error) {
				result, err := tv.EnqueueRefresh(ctx, p.queue)
				return result.Duplicate, err
			},
			PicturesPass: func(ctx context.Context, _ bool) (bool, error) {
				result, err := tv.EnqueueArtwork(ctx, p.queue)
				return result.Duplicate, err
			},
		},
		Feed: tv.Feed{
			Grab: p.tvGrab(), Reader: library.NewSeriesReader(p.library), Indexers: p.tvIndexerConns, Logger: p.logger,
			Libraries: p.libraryIDsOf(tv.MediaType), Broadcasts: p.tvBroadcastSeries,
		},
		CutoffJob: tv.CutoffJob{
			Desired: library.NewDesired(p.library), Series: library.NewSeriesReader(p.library), Settings: p.cache,
			Recycle: p.recycleSuperseded, HandOver: p.handOverSidecars, Logger: p.logger,
		},
		ServerFiles: &tv.ServerFilesJob{
			Writer: tv.ServerFiles{
				FS: p.fsys, Reader: library.NewSeriesReader(p.library), Crossovers: library.NewCrossovers(p.library),
				Roots: settingsview.Roots{Cache: p.cache}, Picture: p.remoteImages().Original, Clock: clock.NewSystem(),
			},
			Libraries: func() []settings.Category { return p.cache.Snapshot().Categories() },
			RootsOf: func(categoryID int64) []settings.RootFolder {
				return p.cache.Snapshot().RootFoldersForCategory(categoryID)
			},
			Logger: p.logger,
		},
		SharedFiles: &tv.SharedFilesJob{Placer: tv.SharedFiles{
			FS: p.fsys, Crossovers: library.NewCrossovers(p.library), Reader: library.NewSeriesReader(p.library),
			Links: library.NewObjectLinks(p.library), Series: p.tvService().Series, Categories: settingsview.Categories{Cache: p.cache},
			Roots: settingsview.Roots{Cache: p.cache},
			RootsOf: func(categoryID int64) []settings.RootFolder {
				return p.cache.Snapshot().RootFoldersForCategory(categoryID)
			},
			Clock: clock.NewSystem(), Logger: p.logger,
		}},
		Searching: tv.Searching{Acquire: p.tvGrab(), Conns: p.tvIndexerConns, Clock: clock.NewSystem()},
		Franchise: tv.Franchising{
			Source: p.wikidataFetcher(), Franchises: library.NewFranchises(p.library), Series: p.tvService().Series, Service: p.tvService(),
			DefaultProfileID: p.defaultQualityProfileID, Categories: settingsview.Categories{Cache: p.cache}, Pictures: tv.NewMissingPictures(),
		},
		Crossovers: &tv.CrossoverJob{
			Crossovers: library.NewCrossovers(p.library), Logger: p.logger,
			Libraries: p.libraryIDsOf(tv.MediaType),
		},
		FranchisePass: &tv.FranchisePass{
			Source: p.wikidataFetcher(), Anime: p.aniListClient(), Franchises: library.NewFranchises(p.library), Crossovers: library.NewCrossovers(p.library),
			Series: p.tvService().Series, Logger: p.logger, Episodes: p.tvService(), Lists: p.tvdbClient(), Clock: clock.NewSystem(),
			Films: p.tvdbClient(), FilmType: movie.MediaType,
			Again: func(ctx context.Context) {
				_, _ = p.queue.Enqueue(ctx, jobs.Request{
					Type: tv.FranchisePassJobType, ActionKey: "tv.franchises.continue", Priority: jobs.PriorityLow, RunAfter: clock.NewSystem().Now().Add(5 * time.Minute),
				})
			},
		},
		Following: tv.Following{
			People: library.NewPeople(p.library), Subscriptions: library.NewSubscriptions(p.library), Source: p.tmdbShared, TVDB: p.tvdbClient(), Wikidata: p.wikidataFetcher(),
			Service: p.tvService(), DefaultProfileID: p.defaultQualityProfileID, Categories: settingsview.Categories{Cache: p.cache},
			Clock: clock.NewSystem(),
		},
		Profiling: tv.Profiling{People: library.NewPeople(p.library), Reader: library.NewSeriesReader(p.library), Source: p.tmdbShared, Albums: p.knownAlbums(), TVDB: p.tvdbClient()},
		Lists:     tv.Lists{Service: p.tvService()},
		Wiring: media.Wiring{Enrich: p.enrichAfterAdd(tv.MediaType), Hunt: p.tvHunt, Adder: p.seriesCatalog(), Pictures: p.seriesCatalog(), // A series is read again at once, as Sonarr's Refresh: it is one work and a handful of requests.
			Refresh: func(ctx context.Context, workID int64) (bool, error) {
				libraries, err := p.workLibraries(ctx, workID)
				if err != nil {
					return false, err
				}
				if len(libraries) == 0 {
					return false, fmt.Errorf("series %d is in no library", workID)
				}
				return false, p.seriesCatalog().Refresh(ctx, libraries[0], workID)
			},
		},
	}
}

// knownAlbums lists an actor's albums on their person page.
func (p *process) knownAlbums() music.KnownAlbums {
	return music.KnownAlbums{Wikidata: p.wikidataFetcher(), Provider: p.musicBrainzProvider(), Identity: library.NewIdentity(p.library)}
}

// musicHunt searches one album the hunt chose and sends the best release.
func (p *process) musicHunt(ctx context.Context, itemID int64) (plan.Outcome, error) {
	indexers, err := p.indexerConns(ctx)
	if err != nil {
		return plan.OutcomeSearched, err
	}
	if len(indexers) == 0 {
		return plan.OutcomeNoAnswer, nil
	}
	result, err := p.musicGrab().SearchAndSend(ctx, itemID, indexers, music.GrabAutomatic, clock.NewSystem().Now())
	switch {
	case errors.Is(err, music.ErrTrackSearchNotSupported):
		return plan.OutcomeNotWanted, nil
	case err != nil:
		return plan.OutcomeSearched, err
	case result.AlreadyInFlight:
		return plan.OutcomeInFlight, nil
	case result.Search.Answered == 0:
		return plan.OutcomeNoAnswer, nil
	}
	if result.Sent != nil || result.Held {
		p.logger.Info("hunt: release chosen", slog.Int64("item_id", itemID), slog.Bool("held", result.Held))
	}
	if len(result.Refusals) > 0 {
		p.logger.Info("hunt: releases refused", slog.Int64("item_id", itemID), slog.Any("refused", result.Refusals))
	}
	return plan.OutcomeSearched, nil
}

// tvHunt searches one season the hunt chose and sends the best release.
func (p *process) tvHunt(ctx context.Context, itemID int64) (plan.Outcome, error) {
	conns, err := p.tvIndexerConns(ctx)
	if err != nil {
		return plan.OutcomeSearched, err
	}
	result, err := p.tvGrab().SearchAndSend(ctx, itemID, conns, dispatch.GrabAutomatic, clock.NewSystem().Now())
	switch {
	case errors.Is(err, tv.ErrNotSearchable):
		return plan.OutcomeNotWanted, nil
	case err != nil:
		return plan.OutcomeSearched, err
	case result.AlreadyInFlight:
		return plan.OutcomeInFlight, nil
	case result.Search.Answered == 0:
		return plan.OutcomeNoAnswer, nil
	}
	if result.Sent != nil || result.Held {
		p.logger.Info("hunt: release chosen", slog.Int64("item_id", itemID), slog.Bool("held", result.Held))
	}
	return plan.OutcomeSearched, nil
}

// musicAdder is music's lookup and add: albums become wanted, artists followed.
func (p *process) musicAdder() music.Adder {
	return music.Adder{
		Provider: p.musicBrainzProvider(), Identity: library.NewIdentity(p.library),
		Desired: library.NewDesired(p.library), People: library.NewPeople(p.library),
		Categories:       settingsview.Categories{Cache: p.cache},
		DefaultProfileID: p.defaultQualityProfileID, Clock: clock.NewSystem(), Logger: p.logger,
		// A failed enqueue is logged by enrichmentPass; the hourly sweep still picks the album up.
		Enrich: func(ctx context.Context) { _, _ = p.enrichmentPass(ctx, false) },
		SearchAlbum: func(ctx context.Context, categoryID, itemID int64) {
			if _, err := music.EnqueueSearchItems(ctx, p.queue, jobs.PriorityInteractive, categoryID, []int64{itemID}); err != nil {
				p.logger.Warn("search added album", slog.Any("error", err))
			}
		},
		ExpandArtist: func(ctx context.Context, subscriptionID int64, search bool) {
			if _, err := follow.Enqueue(ctx, p.queue, subscriptionID, search); err != nil {
				p.logger.Warn("add artist's albums", slog.Any("error", err))
			}
		},
	}
}

// musicFiles places a music file nothing identified as the album a person names.
func (p *process) musicFiles() adapters.MusicFiles {
	return adapters.MusicFiles{
		Unidentified: library.NewUnidentified(p.library), Identity: library.NewIdentity(p.library),
		Provider: p.musicBrainzProvider(), Clock: clock.NewSystem(),
	}
}

// enqueueSharedFiles submits the pass placing episodes two series share into both.
func (p *process) enqueueSharedFiles(ctx context.Context) error {
	return tv.EnqueueSharedFiles(ctx, p.queue)
}

// enqueueServerFilesFor submits the pass for one series, right after an import placed episodes of it.
func (p *process) enqueueServerFilesFor(ctx context.Context, categoryID, workID int64) {
	if _, err := tv.EnqueueServerFilesFor(ctx, p.queue, categoryID, workID); err != nil {
		p.logger.Warn("could not queue the media server files of an imported series", "work_id", workID, "error", err)
	}
	p.recordServerPush(ctx, categoryID, workID, library.PendingCreated)
}

// enqueueReaderFilesFor submits the reader files pass for one comic series, right after an import placed files of it.
func (p *process) enqueueReaderFilesFor(ctx context.Context, categoryID, workID int64) {
	if _, err := comic.EnqueueReaderFilesFor(ctx, p.queue, categoryID, workID); err != nil {
		p.logger.Warn("could not queue the reader files of an imported comic series", "work_id", workID, "error", err)
	}
	p.recordServerPush(ctx, categoryID, workID, library.PendingCreated)
}

// enqueueMovieServerFilesFor submits the pass for one movie, right after an import placed a file of it.
func (p *process) enqueueMovieServerFilesFor(ctx context.Context, categoryID, workID int64) {
	if _, err := movie.EnqueueServerFilesFor(ctx, p.queue, categoryID, workID); err != nil {
		p.logger.Warn("could not queue the media server files of an imported movie", "work_id", workID, "error", err)
	}
	p.recordServerPush(ctx, categoryID, workID, library.PendingCreated)
}

// enqueueAdultServerFilesFor submits the pass for one scene, right after an import placed a file of it.
func (p *process) enqueueAdultServerFilesFor(ctx context.Context, categoryID, workID int64) {
	if _, err := adult.EnqueueServerFilesFor(ctx, p.queue, categoryID, workID); err != nil {
		p.logger.Warn("could not queue the media server files of an imported scene", "work_id", workID, "error", err)
	}
	p.recordServerPush(ctx, categoryID, workID, library.PendingCreated)
}

// enqueueServerFiles submits the passes writing Jellyfin and Kodi files, one per media type that has them.
func (p *process) enqueueServerFiles(ctx context.Context) (jobs.EnqueueResult, error) {
	if _, err := movie.EnqueueServerFiles(ctx, p.queue); err != nil {
		return jobs.EnqueueResult{}, err
	}
	if _, err := adult.EnqueueServerFiles(ctx, p.queue); err != nil {
		return jobs.EnqueueResult{}, err
	}
	if _, err := comic.EnqueueReaderFiles(ctx, p.queue); err != nil {
		return jobs.EnqueueResult{}, err
	}
	return tv.EnqueueServerFiles(ctx, p.queue)
}

// rehashFile records the size and quick hash a file rewritten in place has now.
func (p *process) rehashFile(ctx context.Context, mediaObjectID int64, filePath string) error {
	info, err := p.fsys.Stat(filePath)
	if err != nil {
		return err
	}
	quick, err := library.QuickHash(p.fsys, filePath, info.Size)
	if err != nil {
		return err
	}
	return library.NewTagWriteback(p.library).Rehash(ctx, mediaObjectID, info.Size, quick)
}

// musicJobs are the job types the music module brings.
func (p *process) musicJobs() []media.JobRegistration {
	registrations := p.enrichJobs()
	labelLogos := media.JobRegistration{Definition: music.LabelLogosDefinition, Handler: music.LabelLogosJob{
		Organisations: library.NewOrganisations(p.library), Source: p.wikidataFetcher(), Clock: clock.NewSystem(), Logger: p.logger,
	}}
	collections := media.JobRegistration{Definition: music.CollectionPassDefinition, Handler: music.CollectionPass{
		Wikidata: p.wikidataFetcher(), MusicBrainz: p.musicBrainzProvider(), Franchises: library.NewFranchises(p.library), Logger: p.logger,
		Libraries: workcatalog.EntityLibraries{
			MediaType: string(music.MediaType), Works: library.NewWorks(p.library), People: library.NewPeople(p.library), Cache: p.cache,
		},
	}}
	return append(registrations, p.lyricsJob(), p.tagWritebackJob(), p.artworkJob(), p.discographyCoverageJob(), p.searchCategoryJob(), labelLogos, collections, p.recordingCreditsJob())
}

// enqueueMusicCollections submits the pass that puts albums in the series and franchises they belong to.
func (p *process) enqueueMusicCollections(ctx context.Context) (jobs.EnqueueResult, error) {
	return music.EnqueueCollectionPass(ctx, p.queue)
}

// tvJobs are the job types the TV module brings besides its own typed ones.
func (p *process) tvJobs() []media.JobRegistration {
	return []media.JobRegistration{p.tvRefreshJob(), p.bridgeJob(), p.tvArtworkJob(), p.tvTitleRenameJob()}
}

// tvTitleRenameJob renames episode files named TBA once their title has arrived, through the one rename engine.
func (p *process) tvTitleRenameJob() media.JobRegistration {
	engine := p.renameEngine()
	return media.JobRegistration{Definition: tv.TitleRenameDefinition, Handler: tv.NewTitleRenameJob(tv.TitleRenameConfig{
		Files: library.NewPhysical(p.library),
		Namer: tv.RenameConfig{Series: library.NewSeriesReader(p.library), Clock: clock.NewSystem()},
		Rename: func(ctx context.Context, namer renamejob.Namer, category settings.Category, rootFolderID, workID int64) error {
			_, _, _, err := engine.Start(ctx, namer, category, rootFolderID, workID, false)
			return err
		},
		Libraries: func() []tv.TitleRenameLibrary {
			snapshot := p.cache.Snapshot()
			var libraries []tv.TitleRenameLibrary
			for _, category := range snapshot.Categories() {
				if category.MediaType == tv.MediaType {
					libraries = append(libraries, tv.TitleRenameLibrary{Category: category, Roots: snapshot.RootFoldersForCategory(category.ID)})
				}
			}
			return libraries
		},
		Logger: p.logger,
	})}
}

// tvTitleRenameTask is the registered "Rename episodes whose title arrived" task.
func (p *process) tvTitleRenameTask() jobs.Task {
	return jobs.Task{
		Key: tv.TitleRenameScheduleKey, Name: "Rename episodes whose title arrived", DefaultCadence: tvTitleRenameScheduleCron,
		Tier: string(settings.TierAdvanced), Category: jobs.CategoryLibrary,
		Enqueue: func(ctx context.Context) (jobs.EnqueueResult, error) {
			result, err := tv.EnqueueTitleRename(ctx, p.queue)
			if err != nil {
				p.logger.Warn("enqueue tv title rename", slog.Any("error", err))
			}
			return result, err
		},
	}
}

// movieModule wires movies: the sweep that finds movie files, the add and refresh over TMDB and Radarr's service, and the
// jobs that keep the metadata and pictures current.
func (p *process) movieModule() movie.Module {
	consumer := movie.NewConsumer(movie.ConsumerConfig{
		OtherTypes:    p.otherTypeReadings,
		ParallelFiles: func() int { return p.cache.Snapshot().VideoParallelFiles() },
		FS:            p.fsys, Physical: library.NewPhysical(p.library), Unidentified: library.NewUnidentified(p.library),
		Service: p.movieService(), Clock: clock.NewSystem(), Logger: p.logger, Matcher: p.movieMatcher(),
		Categories: settingsview.Categories{Cache: p.cache},
	})
	catalog := p.movieCatalog()
	return movie.Module{
		Identifying:    p.movieMatcher(),
		Feeds:          p.tmdbFeeds(tmdb.MediaMovie),
		Registrations:  p.movieJobs(),
		TMDBConfigured: func() bool { return p.cache.Snapshot().TMDBConfigured() },
		Sweep: scan.Sweep{
			Consumer: consumer, Include: movie.IsFeature, Claim: movie.ClaimOf,
			Housekeeping: housekeeping.Sweep{
				Categories: settingsview.Categories{Cache: p.cache}, Desired: library.NewDesired(p.library),
				Grain: movie.Module{}.Descriptor().WantedGrain, FS: p.fsys, Logger: p.logger,
			},
			OnSwept: p.afterSweep,
		}, Franchise: catalog,
		Rename:    &movie.RenameConfig{Movies: library.NewSeriesReader(p.library)},
		Profiling: knownfor.Profiling{People: library.NewPeople(p.library), Reader: library.NewSeriesReader(p.library), Source: p.tmdbShared, Albums: p.knownAlbums()},
		Files: movie.Files{
			Resolver: p.movieResolver(),
			Series:   library.NewSeries(p.library), Unidentified: library.NewUnidentified(p.library), Clock: clock.NewSystem(),
			AllowAgain: catalog.AllowAgain,
		},
		ServerFiles: &movie.ServerFilesJob{
			Writer: movie.ServerFiles{
				Sidecar: sidecar.Writer{FS: p.fsys, Picture: p.remoteImages().Original}, Reader: library.NewSeriesReader(p.library),
				Physical: library.NewPhysical(p.library), Identity: library.NewIdentity(p.library),
				Roots: settingsview.Roots{Cache: p.cache}, Clock: clock.NewSystem(),
			},
			Libraries: func() []settings.Category { return p.cache.Snapshot().Categories() },
			RootsOf: func(categoryID int64) []settings.RootFolder {
				return p.cache.Snapshot().RootFoldersForCategory(categoryID)
			},
			Logger: p.logger,
		},
		Feed: movie.Feed{
			Grab: p.movieGrab(), Reader: library.NewSeriesReader(p.library), Indexers: p.movieIndexerConns, Logger: p.logger,
			Libraries: p.libraryIDsOf(movie.MediaType),
		},
		CutoffJob: movie.CutoffJob{
			Desired: library.NewDesired(p.library), Reader: library.NewSeriesReader(p.library), Settings: p.cache,
			Recycle: p.recycleSuperseded, Logger: p.logger,
		},
		Searching: movie.NewSearching(p.movieGrab(), p.movieIndexerConns, clock.NewSystem()),
		Service:   p.movieService(),
		Passes: media.Passes{
			WorksPass: func(ctx context.Context, _ bool) (bool, error) {
				result, err := movie.EnqueueRefresh(ctx, p.queue)
				return result.Duplicate, err
			},
			PicturesPass: func(ctx context.Context, _ bool) (bool, error) {
				result, err := movie.EnqueueArtwork(ctx, p.queue)
				return result.Duplicate, err
			},
		},
		Wiring: media.Wiring{Enrich: p.enrichAfterAdd(movie.MediaType), Adder: catalog, Hunt: p.movieHunt, Pictures: persons.ProviderPictures{Reader: library.NewSeriesReader(p.library), Series: library.NewSeries(p.library), Clock: clock.NewSystem()}, // A movie is read again at once, as Radarr's Refresh: it is one work and a couple of requests.
			Refresh: func(ctx context.Context, workID int64) (bool, error) {
				libraries, err := p.workLibraries(ctx, workID)
				if err != nil {
					return false, err
				}
				if len(libraries) == 0 {
					return false, fmt.Errorf("movie %d is in no library", workID)
				}
				return false, catalog.Refresh(ctx, libraries[0], workID)
			},
		},
	}
}

// movieJobs are the job types the movie module brings.
func (p *process) movieJobs() []media.JobRegistration {
	return []media.JobRegistration{
		p.imdbJob(),
		{Definition: movie.RefreshDefinition, Handler: movie.NewRefreshJob(movie.RefreshConfig{
			Reader: library.NewSeriesReader(p.library), Service: p.movieService(), Clock: clock.NewSystem(), Logger: p.logger,
		})},
		{Definition: movie.UniversePassDefinition, Handler: &movie.UniversePass{
			Source: p.wikidataFetcher(), Franchises: library.NewFranchises(p.library), Logger: p.logger,
		}},
		{Definition: movie.ArtworkDefinition, Handler: movie.NewArtworkJob(p.pictureReader(movie.MediaType), p.patientImages(), p.logger)},
	}
}

// movieGrab builds the movie module's automatic search over the real stores.
func (p *process) movieGrab() movie.Grab {
	blocklist, sightings, filters := library.NewBlocklistStore(p.library), library.NewSightings(p.library), library.NewReleaseFilters(p.library)
	return movie.Grab{
		Search: movie.Search{
			Reader: library.NewSeriesReader(p.library),
			Deps:   works.Deps{Desired: library.NewDesired(p.library), Candidates: statistics.NewCandidates(p.statistics), Settings: p.cache, Clock: clock.NewSystem(), Blocklist: &blocklist, Sightings: &sightings, ReleaseFilters: &filters},
		},
		Automatic: dispatch.Automatic{
			Dispatch: p.dispatchFor(movie.MediaType), Name: "movie",
			FreeSpace: func(categoryID int64) (int64, bool) { return p.cache.Snapshot().AcquisitionHeadroom(categoryID) },
		},
	}
}

// movieHunt searches one movie the hunt chose and sends the best release.
func (p *process) movieHunt(ctx context.Context, itemID int64) (plan.Outcome, error) {
	conns, err := p.movieIndexerConns(ctx)
	if err != nil {
		return plan.OutcomeSearched, err
	}
	result, err := p.movieGrab().SearchAndSend(ctx, itemID, conns, dispatch.GrabAutomatic, clock.NewSystem().Now())
	switch {
	case errors.Is(err, movie.ErrNotSearchable):
		return plan.OutcomeNotWanted, nil
	case err != nil:
		return plan.OutcomeSearched, err
	case result.AlreadyInFlight:
		return plan.OutcomeInFlight, nil
	case result.Search.Answered == 0:
		return plan.OutcomeNoAnswer, nil
	}
	if result.Sent != nil || result.Held {
		p.logger.Info("hunt: release chosen", slog.Int64("item_id", itemID), slog.Bool("held", result.Held))
	}
	return plan.OutcomeSearched, nil
}

// enqueueUniversePass submits the pass that groups films into Wikidata's franchises and universes.
func (p *process) enqueueUniversePass(ctx context.Context) (jobs.EnqueueResult, error) {
	return movie.EnqueueUniversePass(ctx, p.queue)
}

// enqueueFranchisePass submits the pass that finds the franchises series belong to.
func (p *process) enqueueFranchisePass(ctx context.Context) (jobs.EnqueueResult, error) {
	return tv.EnqueueFranchisePass(ctx, p.queue)
}

// enqueueCrossoverPass submits the pass that finds crossover episodes.
func (p *process) enqueueCrossoverPass(ctx context.Context) (jobs.EnqueueResult, error) {
	return tv.EnqueueCrossoverPass(ctx, p.queue)
}

// bookSeriesKeysJob is the one pass that gives the series of both book types their Wikidata keys, brought by the first.
func (p *process) bookSeriesKeysJob(format book.Format) []media.JobRegistration {
	if format.MediaType != book.Formats[0].MediaType {
		return nil
	}
	return []media.JobRegistration{{Definition: book.SeriesKeysDefinition, Handler: book.SeriesKeysPass{
		Formats: book.Formats, Source: p.wikidataFetcher(), Franchises: library.NewFranchises(p.library), Logger: p.logger,
	}}}
}

// enqueueBookSeriesKeys submits the pass that tells each book series its Wikidata item.
func (p *process) enqueueBookSeriesKeys(ctx context.Context) (jobs.EnqueueResult, error) {
	return book.EnqueueSeriesKeys(ctx, p.queue)
}

// bookModule wires one of the two book types: the sweep that finds its files, the add and refresh over Open Library,
// Google Books and Audible, the search and the jobs that keep its metadata and covers current.
// peopleGaps are the ids a person's details readers add: a book author with an Open Library key learns their Wikidata item.
var peopleGaps = []library.IdentityGap{{Has: book.ProviderOpenLibraryAuthor, Lacks: library.ProviderWikidata}}

func (p *process) bookModule(format book.Format) book.Module {
	service := p.bookService(format)
	catalog := p.bookCatalog(format)
	authors := book.AuthorWorks{
		Format: format, People: library.NewPeople(p.library), Reader: library.NewSeriesReader(p.library), Source: service.OpenLibrary,
		Hardcover: hardcover.New(p.providerClient(providerHardcover, nil, httpx.ClientConfig{}), p.providerKey(settings.BookSourceHardcover)), Languages: p.bookLanguages, Wikidata: p.wikidataFetcher(),
	}
	resolver := p.bookResolver(format)
	grab := p.bookGrab(format)
	conns := p.bookIndexerConns(format)
	module := book.Module{Format: format}
	return book.Module{
		Identifying: p.bookMatcher(format),
		Format:      format, Feeds: p.bookFeeds(format),
		Registrations: append([]media.JobRegistration{
			{Definition: format.RefreshDefinition(), Handler: format.NewRefreshJob(library.NewSeriesReader(p.library), service, clock.NewSystem(), p.logger)},
			{Definition: format.ArtworkDefinition(), Handler: format.NewArtworkJob(p.pictureReader(format.MediaType), p.patientImages(), p.logger)},
		}, p.bookSeriesKeysJob(format)...),
		Sweep: scan.Sweep{
			Consumer: book.NewConsumer(book.ConsumerConfig{
				OtherTypes: p.otherTypeReadings,
				FS:         p.fsys, Physical: library.NewPhysical(p.library), Unidentified: library.NewUnidentified(p.library), Service: service,
				Clock: clock.NewSystem(), Logger: p.logger, Matcher: p.bookMatcher(format), Categories: settingsview.Categories{Cache: p.cache},
				Identity: library.NewIdentity(p.library), Desired: library.NewDesired(p.library),
			}),
			Include: format.Includes, Probe: format.Probes,
			Housekeeping: housekeeping.Sweep{
				Categories: settingsview.Categories{Cache: p.cache}, Desired: library.NewDesired(p.library),
				Grain: module.Descriptor().WantedGrain, FS: p.fsys, Logger: p.logger,
			},
			OnSwept: p.afterSweep,
		},
		Files:   book.NewFiles(resolver, library.NewUnidentified(p.library), clock.NewSystem(), p.libraryIdentity(), catalog.AllowAgain),
		Rename:  &book.RenameConfig{Format: format, Reader: library.NewSeriesReader(p.library), Clock: clock.NewSystem()},
		Authors: &authors,
		Follow:  &book.Following{Authors: authors, Catalog: catalog, Hardcover: hardcover.New(p.providerClient(providerHardcover, nil, httpx.ClientConfig{}), p.providerKey(settings.BookSourceHardcover)), Audible: audible.New(p.providerClient(providerAudible, nil, httpx.ClientConfig{}), p.providerClient(providerAudible, nil, httpx.ClientConfig{}), nil)},
		Series: &book.SeriesBooks{
			Franchises: library.NewFranchises(p.library), Reader: library.NewSeriesReader(p.library), Source: p.wikidataFetcher(), Catalog: catalog,
			Lister:      hardcoverSeries{client: hardcover.New(p.readThrough(providerHardcover, p.providerClient(providerHardcover, nil, httpx.ClientConfig{}), metacache.ReadThroughConfig{CachePosts: true}), p.providerKey(settings.BookSourceHardcover))},
			MoreListers: p.moreSeriesListers(format, service),
			Titles:      library.NewWorks(p.library), Languages: p.bookLanguages,
		},
		Feed: book.Feed{
			Format: format, Grab: grab, Reader: library.NewSeriesReader(p.library), Indexers: conns, Logger: p.logger, Libraries: p.libraryIDsOf(format.MediaType),
		},
		CutoffJob: book.CutoffJob{
			Format: format, Desired: library.NewDesired(p.library), Reader: library.NewSeriesReader(p.library),
			Settings: p.cache, Recycle: p.recycleSuperseded, Logger: p.logger,
		},
		Searching: format.NewSearching(grab, conns, clock.NewSystem()),
		Service:   service,
		Passes: media.Passes{
			WorksPass: func(ctx context.Context, _ bool) (bool, error) {
				result, err := format.EnqueueRefresh(ctx, p.queue)
				return result.Duplicate, err
			},
			PeoplePass: p.enqueuePeopleGaps,
			PicturesPass: func(ctx context.Context, _ bool) (bool, error) {
				result, err := format.EnqueueArtwork(ctx, p.queue)
				return result.Duplicate, err
			},
		},
		Wiring: media.Wiring{Enrich: p.enrichAfterAdd(format.MediaType), Adder: catalog, Pictures: persons.ProviderPictures{Reader: library.NewSeriesReader(p.library), Series: library.NewSeries(p.library), Clock: clock.NewSystem()}, Hunt: func(ctx context.Context, itemID int64) (plan.Outcome, error) {
			found, err := conns(ctx)
			if err != nil {
				return plan.OutcomeSearched, err
			}
			result, err := grab.SearchAndSend(ctx, itemID, found, dispatch.GrabAutomatic, clock.NewSystem().Now())
			switch {
			case errors.Is(err, book.ErrNotSearchable):
				return plan.OutcomeNotWanted, nil
			case err != nil:
				return plan.OutcomeSearched, err
			case result.AlreadyInFlight:
				return plan.OutcomeInFlight, nil
			case result.Search.Answered == 0:
				return plan.OutcomeNoAnswer, nil
			}
			if result.Sent != nil || result.Held {
				p.logger.Info("hunt: release chosen", slog.Int64("item_id", itemID), slog.Bool("held", result.Held))
			}
			return plan.OutcomeSearched, nil
		}, // A book is read again at once, as Readarr's Refresh: it is one work and a few requests.
			Refresh: func(ctx context.Context, workID int64) (bool, error) {
				libraries, err := p.workLibraries(ctx, workID)
				if err != nil {
					return false, err
				}
				if len(libraries) == 0 {
					return false, fmt.Errorf("%s %d is in no library", format.MediaType, workID)
				}
				return false, catalog.Refresh(ctx, libraries[0], workID)
			},
		},
	}
}

// bookGrab builds a book type's automatic search over the real stores.
func (p *process) bookGrab(format book.Format) book.Grab {
	blocklist, sightings, filters := library.NewBlocklistStore(p.library), library.NewSightings(p.library), library.NewReleaseFilters(p.library)
	return book.Grab{
		Search: book.Search{
			Format: format,
			Reader: library.NewSeriesReader(p.library),
			Deps:   works.Deps{Desired: library.NewDesired(p.library), Candidates: statistics.NewCandidates(p.statistics), Settings: p.cache, Clock: clock.NewSystem(), Blocklist: &blocklist, Sightings: &sightings, ReleaseFilters: &filters},
		},
		Automatic: dispatch.Automatic{
			Dispatch: p.dispatchFor(format.MediaType), Name: format.MediaType,
			FreeSpace: func(categoryID int64) (int64, bool) { return p.cache.Snapshot().AcquisitionHeadroom(categoryID) },
		},
	}
}

// adultModule wires the adult type's sweep: its consumer, the video files it reads, the add and refresh over the
// providers and the jobs that keep its metadata and pictures current.
func (p *process) adultModule() adult.Module {
	service := p.adultService()
	catalog := p.adultCatalog()
	grab := p.adultGrab()
	conns := p.adultIndexerConns
	resolver := p.adultResolver()
	return adult.Module{
		Identifying: p.adultMatcher(),
		Registrations: []media.JobRegistration{
			{Definition: adult.RefreshDefinition(), Handler: adult.NewRefreshJob(library.NewSeriesReader(p.library), service, clock.NewSystem(), p.logger)},
			{Definition: adult.ServerFilesDefinition, Handler: adult.ServerFilesJob{
				Writer: adult.ServerFiles{
					Sidecar: sidecar.Writer{FS: p.fsys, Picture: p.remoteImages().Original}, Reader: library.NewSeriesReader(p.library),
					Physical: library.NewPhysical(p.library), Identity: library.NewIdentity(p.library),
					Roots: settingsview.Roots{Cache: p.cache}, Clock: clock.NewSystem(),
				},
				Libraries: func() []settings.Category { return p.cache.Snapshot().Categories() },
				RootsOf: func(categoryID int64) []settings.RootFolder {
					return p.cache.Snapshot().RootFoldersForCategory(categoryID)
				},
				Logger: p.logger,
			}},
			{Definition: adult.ArtworkDefinition(), Handler: adult.NewArtworkJob(p.pictureReader(adult.MediaType), p.patientImages(), p.logger)},
			{Definition: adult.PerformersDefinition(), Handler: adult.Performers{Service: service, People: library.NewPeople(p.library), Wikidata: p.wikidataFetcher(), Clock: clock.NewSystem(), Logger: p.logger}},
		},
		Sweep: scan.Sweep{
			Consumer: adult.NewConsumer(adult.ConsumerConfig{
				OtherTypes:    p.otherTypeReadings,
				ParallelFiles: func() int { return p.cache.Snapshot().VideoParallelFiles() },
				FS:            p.fsys, Physical: library.NewPhysical(p.library), Unidentified: library.NewUnidentified(p.library), Service: service,
				Clock: clock.NewSystem(), Logger: p.logger, Matcher: p.adultMatcher(), Categories: settingsview.Categories{Cache: p.cache},
			}),
			Include:     adult.IsScene,
			GatherFiles: adult.ScanGather,
			Housekeeping: housekeeping.Sweep{
				Categories: settingsview.Categories{Cache: p.cache}, Desired: library.NewDesired(p.library),
				Grain: adult.Module{}.Descriptor().WantedGrain, FS: p.fsys, Logger: p.logger,
			},
			OnSwept: p.afterSweep,
		},
		Files:  adult.NewFiles(resolver, library.NewUnidentified(p.library), clock.NewSystem(), catalog.AllowAgain),
		Rename: &adult.RenameConfig{Reader: library.NewSeriesReader(p.library), Clock: clock.NewSystem()},
		Follow: &adult.Following{
			Service: service, Catalog: catalog, People: library.NewPeople(p.library), Studios: library.NewSubscriptions(p.library),
			Now: func() time.Time { return clock.NewSystem().Now() }, Seeds: adult.NewSeeds(),
			Sibling: func(categoryID int64, lane adult.Lane) (int64, bool) {
				snapshot := p.cache.Snapshot()
				if own, found := snapshot.Category(categoryID); found && own.Kind == string(lane) {
					return categoryID, true
				}
				for _, category := range snapshot.Categories() {
					if category.MediaType == adult.MediaType && category.Kind == string(lane) {
						return category.ID, true
					}
				}
				return 0, false
			},
		},
		Scenes:  &adult.PerformerScenes{Service: service, People: library.NewPeople(p.library), Studios: library.NewSubscriptions(p.library)},
		Service: service,
		Feeds:   p.adultFeeds(),
		Feed: adult.Feed{
			Grab: grab, Reader: library.NewSeriesReader(p.library), Indexers: conns, Logger: p.logger, Libraries: p.libraryIDsOf(adult.MediaType),
		},
		CutoffJob: adult.CutoffJob{
			Desired: library.NewDesired(p.library), Reader: library.NewSeriesReader(p.library), Settings: p.cache, Recycle: p.recycleSuperseded, Logger: p.logger,
		},
		Searching: adult.NewSearching(grab, conns, clock.NewSystem()),
		Passes: media.Passes{
			WorksPass: func(ctx context.Context, _ bool) (bool, error) {
				result, err := adult.EnqueueRefresh(ctx, p.queue)
				return result.Duplicate, err
			},
			PeoplePass: func(ctx context.Context, _ bool) (bool, error) {
				result, err := adult.EnqueuePerformers(ctx, p.queue)
				return result.Duplicate, err
			},
			PicturesPass: func(ctx context.Context, _ bool) (bool, error) {
				result, err := adult.EnqueueArtwork(ctx, p.queue)
				return result.Duplicate, err
			},
		},
		Wiring: media.Wiring{Enrich: p.enrichAfterAdd(adult.MediaType), Adder: catalog, Pictures: persons.ProviderPictures{Reader: library.NewSeriesReader(p.library), Series: library.NewSeries(p.library), Clock: clock.NewSystem()}, Hunt: func(ctx context.Context, itemID int64) (plan.Outcome, error) {
			found, err := conns(ctx)
			if err != nil {
				return plan.OutcomeSearched, err
			}
			result, err := grab.SearchAndSend(ctx, itemID, found, dispatch.GrabAutomatic, clock.NewSystem().Now())
			switch {
			case errors.Is(err, adult.ErrNotSearchable):
				return plan.OutcomeNotWanted, nil
			case err != nil:
				return plan.OutcomeSearched, err
			case result.AlreadyInFlight:
				return plan.OutcomeInFlight, nil
			case result.Search.Answered == 0:
				return plan.OutcomeNoAnswer, nil
			}
			if result.Sent != nil || result.Held {
				p.logger.Info("hunt: release chosen", slog.Int64("item_id", itemID), slog.Bool("held", result.Held))
			}
			return plan.OutcomeSearched, nil
		}, // A scene is read again at once, as Whisparr's Refresh: it is one work and a few requests.
			Refresh: func(ctx context.Context, workID int64) (bool, error) {
				libraries, err := p.workLibraries(ctx, workID)
				if err != nil {
					return false, err
				}
				if len(libraries) == 0 {
					return false, fmt.Errorf("%s %d is in no library", adult.MediaType, workID)
				}
				return false, catalog.Refresh(ctx, libraries[0], workID)
			},
		},
	}
}

// adultGrab builds the adult type's automatic search over the real stores.
func (p *process) adultGrab() adult.Grab {
	blocklist, sightings, filters := library.NewBlocklistStore(p.library), library.NewSightings(p.library), library.NewReleaseFilters(p.library)
	return adult.Grab{
		Search: adult.Search{
			Reader:   library.NewSeriesReader(p.library),
			Physical: library.NewPhysical(p.library),
			Deps:     works.Deps{Desired: library.NewDesired(p.library), Candidates: statistics.NewCandidates(p.statistics), Settings: p.cache, Clock: clock.NewSystem(), Blocklist: &blocklist, Sightings: &sightings, ReleaseFilters: &filters},
		},
		Automatic: dispatch.Automatic{
			Dispatch: p.dispatchFor(adult.MediaType), Name: adult.MediaType,
			FreeSpace: func(categoryID int64) (int64, bool) { return p.cache.Snapshot().AcquisitionHeadroom(categoryID) },
		},
	}
}

// acceptThreshold is import.auto_commit_confidence as the settings hold it now, for every media type's accept rule.
func (p *process) acceptThreshold() float64 { return p.cache.Snapshot().ImportAutoCommitConfidence() }

// personReaders are the sources that fill a person's page when it is opened: the performer servers and TMDB.
func (p *process) personReaders(people library.People) []namedPersonReader {
	performers := adult.Performers{Service: p.adultService(), People: people, Wikidata: p.wikidataFetcher(), Clock: clock.NewSystem(), Logger: p.logger}
	tmdbPeople := knownfor.Profiling{People: people, Reader: library.NewSeriesReader(p.library), Source: p.tmdbShared}
	return []namedPersonReader{
		{name: "performer servers", read: func(ctx context.Context, personID int64) error {
			if err := performers.Read(ctx, personID); err != nil && !errors.Is(err, adult.ErrNoServerKnows) {
				return err
			}
			return nil
		}},
		{name: "tmdb", read: tmdbPeople.Details},
		{name: "display name", read: knownfor.DisplayNames{People: people, Source: p.wikidataFetcher()}.Read},
		{name: "book authors", read: func(ctx context.Context, personID int64) error {
			source, ok := p.bookService(book.Ebook).OpenLibrary.(interface {
				Author(ctx context.Context, authorID string) (openlibrary.Author, error)
			})
			if !ok {
				return nil
			}
			return book.AuthorProfiles{People: people, Source: source}.Read(ctx, personID)
		}},
	}
}

// refreshArtistNow refreshes a music artist whose page is open ahead of the background sweeps.
func (p *process) refreshArtistNow(ctx context.Context, personID int64) error {
	_, err := music.EnqueueRefreshArtistNow(ctx, p.queue, personID)
	return err
}

// The resolvers below are the only place a media type's resolver is built: scan, import and watch take the same
// value, so they share one lock and one threshold.

// tvMatcher is the TV type's IDENTIFY, with its own memory of the series each library folder is.
func (p *process) tvMatcher() tv.Matcher {
	return tv.NewMatcher(tv.Matcher{Resolver: p.tvResolver(), FS: p.fsys, Clock: clock.NewSystem(), Reader: library.NewSeriesReader(p.library)})
}

func (p *process) tvResolver() tv.Resolver {
	return tv.Resolver{
		Service: p.tvService(), Reader: library.NewSeriesReader(p.library), Clock: clock.NewSystem(), Logger: p.logger,
		DefaultProfileID: p.defaultQualityProfileID, Categories: settingsview.Categories{Cache: p.cache}, Threshold: p.acceptThreshold,
		Locks: p.locksFor("tv"), Enrich: p.enrichAfterAdd("tv"),
	}
}

// movieMatcher is the movie type's IDENTIFY, one for its import and its library scan.
func (p *process) movieMatcher() movie.Matcher {
	return movie.Matcher{Resolver: p.movieResolver(), FS: p.fsys, Clock: clock.NewSystem()}
}

func (p *process) movieResolver() movie.Resolver {
	return movie.Resolver{
		Service: p.movieService(), Reader: library.NewSeriesReader(p.library), Logger: p.logger,
		DefaultProfileID: p.defaultQualityProfileID, Categories: settingsview.Categories{Cache: p.cache}, Threshold: p.acceptThreshold,
		Locks: p.locksFor("movie"), Enrich: p.enrichAfterAdd("movie"),
	}
}

// bookMatcher is a book format's IDENTIFY, one for its import and its library scan.
func (p *process) bookMatcher(format book.Format) book.Matcher {
	return book.Matcher{Resolver: p.bookResolver(format), FS: p.fsys, Tags: p.mediaTool()}
}

func (p *process) bookResolver(format book.Format) book.Resolver {
	return book.Resolver{
		Service: p.bookService(format), Logger: p.logger, DefaultProfileID: p.defaultQualityProfileID,
		Categories: settingsview.Categories{Cache: p.cache}, Threshold: p.acceptThreshold, Locks: p.locksFor("book"), Enrich: p.enrichAfterAdd(format.MediaType),
		Languages: p.bookLanguages, Named: book.NewNamedBooks(),
	}
}

// bookLanguages are the languages a book library prefers: its editions, and the books a collection lists.
func (p *process) bookLanguages(int64) []string {
	return settings.LanguageProfileFor(p.cache.Snapshot().DefaultLanguages(), false).AudioPreferred
}

// adultMatcher is the adult type's IDENTIFY, one for its import and its library scan.
func (p *process) adultMatcher() adult.Matcher {
	return adult.Matcher{Resolver: p.adultResolver(), FS: p.fsys, Phashes: library.NewPhysical(p.library)}
}

func (p *process) adultResolver() adult.Resolver {
	return adult.Resolver{
		Service: p.adultService(), Logger: p.logger, DefaultProfileID: p.defaultQualityProfileID,
		Categories: settingsview.Categories{Cache: p.cache}, Threshold: p.acceptThreshold, Locks: p.locksFor("adult"), Enrich: p.enrichAfterAdd("adult"), Listed: adult.NewListedScenes(),
	}
}

// comicRecords is the comic service's view of the active definitions; a nil provider must not become a non-nil interface.
func (p *process) comicRecords(key string) comic.RecordProvider {
	provider := p.records.get(key)
	if provider == nil {
		return nil
	}
	return provider
}

// movieRecords is the movie service's view of the active definitions.
func (p *process) movieRecords(key string) movie.RecordProvider {
	provider := p.records.get(key)
	if provider == nil {
		return nil
	}
	return provider
}

// tvRecords is the TV service's view of the active definitions.
func (p *process) tvRecords(key string) tv.RecordProvider {
	provider := p.records.get(key)
	if provider == nil {
		return nil
	}
	return provider
}

// bookRecords is the book service's view of the active definitions.
func (p *process) bookRecords(key string) book.RecordProvider {
	provider := p.records.get(key)
	if provider == nil {
		return nil
	}
	return provider
}

// comicService is the comic service over the six providers, each on its own bucket and pace.
func (p *process) comicService() comic.Service {
	client := func(name string) *httpx.Client { return p.providerClient(name, nil, httpx.ClientConfig{}) }
	metronKey := p.providerKey(settings.ComicSourceMetron)
	return comic.Service{
		Sources: comic.Sources{
			ComicVine:    comicvine.New(client(settings.ComicSourceComicVine), p.providerKey(settings.ComicSourceComicVine)),
			Metron:       metron.New(client(settings.ComicSourceMetron), func() (string, string) { user, password, _ := strings.Cut(metronKey(), ":"); return user, password }),
			GCD:          gcd.New(p.providerClient(settings.ComicSourceGCD, nil, httpx.ClientConfig{Timeout: 120 * time.Second})), // comics.org answers a title search in up to a minute
			AniList:      anilist.New(client(providerAniList)),
			MangaUpdates: mangaupdates.New(client(settings.ComicSourceMangaUpdates)),
			MangaDex:     mangadex.New(client(settings.ComicSourceMangaDex)),
			Wikidata:     p.wikidataFetcher(),
			Records:      p.comicRecords,
			Local:        p.localMetadata(),
			Logger:       p.logger,
		},
		KindOf: func(categoryID int64) string {
			category, found := p.cache.Snapshot().Category(categoryID)
			if !found {
				return comic.KindComics
			}
			return category.Kind
		},
		ProvidersOf: func(categoryID int64) []string {
			snapshot := p.cache.Snapshot()
			category, found := snapshot.Category(categoryID)
			if !found {
				return nil
			}
			return snapshot.MetadataSourcesFor(category)
		},
		OptionOf: func(categoryID int64, key, fallback string) string {
			category, found := p.cache.Snapshot().Category(categoryID)
			if !found {
				return fallback
			}
			return category.FileManagement.ModuleOption(key, fallback)
		},
		Series: library.NewSeries(p.library), Exclusions: library.NewExclusions(p.library), Reader: library.NewSeriesReader(p.library), Desired: library.NewDesired(p.library),
		Clock: clock.NewSystem(),
		ProfileFor: func(categoryID int64) int64 {
			category, found := p.cache.Snapshot().Category(categoryID)
			if !found {
				return p.defaultQualityProfileID
			}
			return settingsview.Categories{Cache: p.cache}.ProfileFor(category, p.defaultQualityProfileID)
		},
	}
}

// comicGrab builds the comic type's automatic search over the real stores.
func (p *process) comicGrab() comic.Grab {
	blocklist, sightings, filters := library.NewBlocklistStore(p.library), library.NewSightings(p.library), library.NewReleaseFilters(p.library)
	return comic.Grab{
		Search: comic.Search{
			Reader: library.NewSeriesReader(p.library), KindOf: p.comicService().KindOf, OptionOf: p.comicService().OptionOf,
			Deps: works.Deps{Desired: library.NewDesired(p.library), Candidates: statistics.NewCandidates(p.statistics), Settings: p.cache, Clock: clock.NewSystem(), Blocklist: &blocklist, Sightings: &sightings, ReleaseFilters: &filters},
		},
		Automatic: dispatch.Automatic{
			Dispatch: p.dispatchFor(comic.MediaType), Name: comic.MediaType,
			FreeSpace: func(categoryID int64) (int64, bool) { return p.cache.Snapshot().AcquisitionHeadroom(categoryID) },
		},
	}
}

// comicResolver finds or adds the series a file or a download names.
// comicMatcher is the comic IDENTIFY its import and its library scan ask.
func (p *process) comicMatcher() comic.Matcher {
	return comic.Matcher{Resolver: p.comicResolver(), FS: p.fsys}
}

func (p *process) comicResolver() comic.Resolver {
	return comic.Resolver{
		Service: p.comicService(), Logger: p.logger, Categories: settingsview.Categories{Cache: p.cache}, DefaultProfileID: p.defaultQualityProfileID,
		Locks: p.locksFor("comic"), Enrich: p.enrichAfterAdd("comic"), Threshold: p.acceptThreshold, Named: comic.NewNamedSeries(),
		Languages: func(categoryID int64) []string {
			category, found := p.cache.Snapshot().Category(categoryID)
			return settings.LanguageProfileFor(p.cache.Snapshot().DefaultLanguages(), found && category.Kind == "manga").AudioPreferred
		},
	}
}

// comicCatalog is the comic type's add over the providers, as an import adds a series.
func (p *process) comicCatalog() comic.Catalog {
	return comic.Catalog{Service: p.comicService(), Categories: settingsview.Categories{Cache: p.cache}, DefaultProfileID: p.defaultQualityProfileID}
}

// comicModule wires the comic type: the add and refresh over the providers and the jobs that keep its metadata current.
func (p *process) comicModule() comic.Module {
	service := p.comicService()
	catalog := comic.Catalog{Service: service, Categories: settingsview.Categories{Cache: p.cache}, DefaultProfileID: p.defaultQualityProfileID}
	resolver := p.comicResolver()
	grab := p.comicGrab()
	conns := p.comicIndexerConns
	readerFiles := &comic.ReaderFiles{
		FS: p.fsys, Reader: library.NewSeriesReader(p.library), Roots: settingsview.Roots{Cache: p.cache}, Clock: clock.NewSystem(), Logger: p.logger,
		KindOf: service.KindOf, OptionOf: service.OptionOf, Rehash: p.rehashFile, KeepOld: p.recycleRewritten,
		RootsOf: func(categoryID int64) []settings.RootFolder {
			return p.cache.Snapshot().RootFoldersForCategory(categoryID)
		},
	}
	var follow *comic.Following
	creators, vineOK := service.ComicVine.(comic.CreatorSource)
	metronCreators, metronOK := service.Metron.(comic.MetronCreators)
	if vineOK || metronOK {
		follow = &comic.Following{People: library.NewPeople(p.library), Catalog: catalog}
		if vineOK {
			follow.Source = creators
		}
		if metronOK {
			follow.Metron = metronCreators
		}
	}
	comicCovers := comic.NewCoverJob(comic.CoverJobConfig{
		Artworks: library.NewArtworks(p.library), Pictures: library.NewWorks(p.library), Roots: settingsview.Roots{Cache: p.cache},
		FS: p.fsys, ImagesDir: p.config.Paths.MediaCoverDir, Clock: clock.NewSystem(), Logger: p.logger, Crops: p.imageCrops().CropOf,
	})
	return comic.Module{
		Identifying: p.comicMatcher(),
		Feeds:       mangafeeds.Feeds{Charts: p.aniListClient(), Kind: comic.AddKindSeries, Provider: comic.ProviderAniListManga, Clock: clock.NewSystem()},
		Follow:      follow,
		Covers:      comicCovers,
		ReaderFiles: readerFiles,
		Rename:      &comic.RenameConfig{Reader: library.NewSeriesReader(p.library), Clock: clock.NewSystem()},
		Feed: comic.Feed{
			Grab: grab, Reader: library.NewSeriesReader(p.library), Indexers: conns, Logger: p.logger, Libraries: p.libraryIDsOf(comic.MediaType),
		},
		CutoffJob: comic.CutoffJob{
			Desired: library.NewDesired(p.library), Reader: library.NewSeriesReader(p.library), Settings: p.cache, Recycle: p.recycleSuperseded, Logger: p.logger,
		},
		Searching: comic.NewSearching(grab, conns, clock.NewSystem()),
		Files: comic.Files{
			Resolver: resolver, FS: p.fsys, Unidentified: library.NewUnidentified(p.library), Physical: library.NewPhysical(p.library), Clock: clock.NewSystem(),
			Identity: p.libraryIdentity(), AllowAgain: catalog.AllowAgain, RootPath: func(id int64) (string, bool) {
				root, found := p.cache.Snapshot().RootFolder(id)
				return root.Path, found
			},
		},
		Sweep: scan.Sweep{
			Consumer: comic.NewConsumer(comic.ConsumerConfig{
				OtherTypes: p.otherTypeReadings,
				FS:         p.fsys, Physical: library.NewPhysical(p.library), Unidentified: library.NewUnidentified(p.library), Service: service,
				Clock: clock.NewSystem(), Logger: p.logger, Matcher: p.comicMatcher(),
				Identity: library.NewIdentity(p.library), Desired: library.NewDesired(p.library),
			}),
			Include: comic.Includes, Probe: func(string) bool { return false },
			Housekeeping: housekeeping.Sweep{
				Categories: settingsview.Categories{Cache: p.cache}, Desired: library.NewDesired(p.library),
				Grain: comic.Module{}.Descriptor().WantedGrain, FS: p.fsys, Logger: p.logger,
			},
			OnSwept: p.afterSweep,
		},
		Registrations: []media.JobRegistration{
			{Definition: comic.RefreshDefinition(), Handler: comic.NewRefreshJob(library.NewSeriesReader(p.library), service, clock.NewSystem(), p.logger)},
			{Definition: comic.ArtworkDefinition(), Handler: comic.NewArtworkJob(p.pictureReader(comic.MediaType), p.patientImages(), p.logger)},
			{Definition: comic.CoverDefinition, Handler: comicCovers},
			{Definition: comic.ReaderFilesDefinition, Handler: comic.ReaderFilesJob{
				Writer:    *readerFiles,
				Libraries: func() []settings.Category { return p.cache.Snapshot().Categories() },
				RootsOf: func(categoryID int64) []settings.RootFolder {
					return p.cache.Snapshot().RootFoldersForCategory(categoryID)
				},
				Logger: p.logger,
			}},
		},
		Service: service,
		Passes: media.Passes{
			WorksPass: func(ctx context.Context, _ bool) (bool, error) {
				result, err := comic.EnqueueRefresh(ctx, p.queue)
				return result.Duplicate, err
			},
			PicturesPass: func(ctx context.Context, _ bool) (bool, error) {
				if _, err := comic.EnqueueCovers(ctx, p.queue); err != nil {
					p.logger.Warn("enqueue comic covers from files", slog.Any("error", err))
				}
				result, err := comic.EnqueueArtwork(ctx, p.queue)
				return result.Duplicate, err
			},
		},
		Wiring: media.Wiring{
			Enrich:   p.enrichAfterAdd(comic.MediaType),
			Adder:    catalog,
			Pictures: persons.ProviderPictures{Reader: library.NewSeriesReader(p.library), Series: library.NewSeries(p.library), Clock: clock.NewSystem()},
			Hunt: func(ctx context.Context, itemID int64) (plan.Outcome, error) {
				found, err := conns(ctx)
				if err != nil {
					return plan.OutcomeSearched, err
				}
				result, err := grab.SearchAndSend(ctx, itemID, found, dispatch.GrabAutomatic, clock.NewSystem().Now())
				switch {
				case errors.Is(err, comic.ErrNotSearchable):
					return plan.OutcomeNotWanted, nil
				case err != nil:
					return plan.OutcomeSearched, err
				case result.AlreadyInFlight:
					return plan.OutcomeInFlight, nil
				case result.Search.Answered == 0:
					return plan.OutcomeNoAnswer, nil
				}
				return plan.OutcomeSearched, nil
			},
			Refresh: func(ctx context.Context, workID int64) (bool, error) {
				libraries, err := p.workLibraries(ctx, workID)
				if err != nil {
					return false, err
				}
				if len(libraries) == 0 {
					return false, fmt.Errorf("%s %d is in no library", comic.MediaType, workID)
				}
				return false, catalog.Refresh(ctx, libraries[0], workID)
			},
		},
	}
}

// musicServerAsker gives music's scan the MusicBrainz ids a media server holds for the album folder of a file.
type musicServerAsker struct{ asker *localAsker }

// AlbumIDsByPath implements music.ServerAsker; a server that cannot find the path, or holds no ids, answers none.
func (m musicServerAsker) AlbumIDsByPath(ctx context.Context, categoryID int64, absPath string) (music.ServerAlbumIDs, bool) {
	item, found, err := m.asker.AskByPath(ctx, categoryID, absPath)
	if err != nil || !found || item.MediaType != "music" {
		return music.ServerAlbumIDs{}, false
	}
	ids := music.ServerAlbumIDs{ReleaseGroup: item.IDs["musicbrainzreleasegroup"], Release: item.IDs["musicbrainzalbum"]}
	return ids, ids != (music.ServerAlbumIDs{})
}

// adultRecords is the adult service's view of the active definitions.
func (p *process) adultRecords(key string) adult.RecordProvider {
	provider := p.records.get(key)
	if provider == nil {
		return nil
	}
	return provider
}

// workLibraries answers the libraries that want a work, else those of the root folders it lies on, so a scanned work refreshes too.
func (p *process) workLibraries(ctx context.Context, workID int64) ([]int64, error) {
	roots, libraries, err := library.NewWorks(p.library).Places(ctx, workID)
	if err != nil || len(libraries) > 0 {
		return libraries, err
	}
	snapshot := p.cache.Snapshot()
	for _, root := range roots {
		for _, id := range snapshot.CategoriesForRootFolder(root) {
			if !slices.Contains(libraries, id) {
				libraries = append(libraries, id)
			}
		}
	}
	return libraries, nil
}

// tmdbFeeds is the recommendation feeds of film (tmdb.MediaMovie) or TV (tmdb.MediaTV) libraries, read from TMDB's charts.
func (p *process) tmdbFeeds(kind string) media.Recommending {
	p.tvService()
	feeds := tmdbfeeds.Feeds{
		Media: kind, Charts: p.tmdbShared, Clock: clock.NewSystem(), Configured: func() bool { return p.cache.Snapshot().TMDBConfigured() },
	}
	if kind == tmdb.MediaTV {
		feeds.Detail = func(ctx context.Context, id int64) (tmdbfeeds.Detail, error) {
			series, err := p.tmdbShared.Series(ctx, id)
			if err != nil {
				return tmdbfeeds.Detail{}, err
			}
			detail := tmdbfeeds.Detail{Certification: series.ContentRating("US"), TVDBID: series.ExternalIDs.TVDB}
			for _, network := range series.Networks {
				detail.Networks = append(detail.Networks, network.Name)
			}
			return detail, nil
		}
		anime := feeds
		anime.Anime, anime.TVDBProvider = true, tv.ProviderTVDB
		return seriesFeeds{
			series: feeds,
			anime:  media.JoinedFeeds{anifeeds.Feeds{Charts: p.aniListClient(), Resolve: p.resolveSeriesEntry, Clock: clock.NewSystem()}, anime},
			isAnime: func(categoryID int64) bool {
				category, found := p.cache.Snapshot().Category(categoryID)
				return found && category.Kind == "anime"
			},
		}
	}
	feeds.Detail = func(ctx context.Context, id int64) (tmdbfeeds.Detail, error) {
		film, err := p.tmdbShared.Movie(ctx, id)
		if err != nil {
			return tmdbfeeds.Detail{}, err
		}
		detail := tmdbfeeds.Detail{Certification: film.Certification("US")}
		for _, company := range film.Companies {
			detail.Networks = append(detail.Networks, company.Name)
		}
		detail.Credits = topBilledCast(film.Credits.Cast)
		return detail, nil
	}
	return feeds
}

// musicFeeds is the recommendation feeds of music libraries: Last.fm, ListenBrainz and Deezer side by side.
func (p *process) musicFeeds() media.Recommending {
	// One classifier for every source: audio dramas and audiobooks are not music.
	return music.WithoutSpokenWord{Inner: p.unfilteredMusicFeeds(), Source: music.BrainzSpoken{Provider: p.musicBrainzProvider()}, Logger: p.logger}
}

// unfilteredMusicFeeds is every music chart before spoken word is taken out of it.
func (p *process) unfilteredMusicFeeds() media.JoinedFeeds {
	names := persons.MusicNames{Provider: p.musicBrainzProvider()}
	joined := media.JoinedFeeds{
		p.lastFMFeeds(),
		lbfeeds.Feeds{
			Charts:         listenbrainz.New(p.providerClient(providerListenBrainz, nil, httpx.ClientConfig{})),
			ArtistProvider: music.ProviderArtist, AlbumProvider: music.ProviderReleaseGroup,
		},
		deezerfeeds.Feeds{
			Charts: deezer.New(p.providerClient(providerDeezer, nil, httpx.ClientConfig{})), Names: names,
			ArtistProvider: music.ProviderArtist, AlbumProvider: music.ProviderReleaseGroup,
		},
	}
	return joined
}

// spokenFeeds offers an audiobook library what music's charts name that is spoken word: the Audio drama and Children's
// libraries, else the first audiobook library, as for a refused album in the add search.
func (p *process) spokenFeeds(format book.Format) media.Recommending {
	return music.SpokenFeeds{
		Inner: p.unfilteredMusicFeeds(), Source: music.BrainzSpoken{Provider: p.musicBrainzProvider()}, Logger: p.logger, AddKind: format.MediaType, Provider: format.Provider(book.ProviderMusicBrainz),
		MusicCategory: func() int64 {
			for _, category := range p.cache.Snapshot().Categories() {
				if category.MediaType == "music" && category.LibraryID == 0 {
					return category.ID
				}
			}
			return 0
		},
		Offered: func(categoryID int64) bool {
			return spokenWordLibrary(p.cache.Snapshot().Categories(), format.MediaType, categoryID, p.unsearchedKind)
		},
	}
}

// spokenWordLibrary says the audiobook library is where spoken-word albums go: one of the kinds made for them, or the
// first audiobook library when there is none.
func spokenWordLibrary(categories []settings.Category, mediaType string, categoryID int64, unsearched func(settings.Category) bool) bool {
	var first int64
	madeForIt, isOne := false, false
	for _, category := range categories {
		if category.MediaType != mediaType || category.LibraryID != 0 || unsearched(category) {
			continue
		}
		if category.Kind == "audio_drama" || category.Kind == "kids" {
			madeForIt = true
			isOne = isOne || category.ID == categoryID
		}
		if first == 0 {
			first = category.ID
		}
	}
	if madeForIt {
		return isOne
	}
	return first == categoryID
}

// lastFMFeeds is the recommendation feeds of music libraries, from Last.fm's charts and the library's own artists and genres.
func (p *process) lastFMFeeds() media.Recommending {
	key := p.providerKey(settings.SourceLastFM)
	return lastfmfeeds.Feeds{
		Charts:         lastfm.New(p.providerClient(providerLastFM, nil, httpx.ClientConfig{}), key),
		Names:          persons.MusicNames{Provider: p.musicBrainzProvider()},
		Taste:          musicTaste{pool: library.NewRecommendations(p.library)},
		ArtistProvider: music.ProviderArtist, AlbumProvider: music.ProviderReleaseGroup, Clock: clock.NewSystem(),
		Configured: func() bool { return key() != "" },
	}
}

type musicTaste struct{ pool library.Recommendations }

func (t musicTaste) Artists(ctx context.Context, categoryID int64, limit int) ([]string, error) {
	return t.pool.TopHeldArtists(ctx, categoryID, int64(limit))
}

func (t musicTaste) Genres(ctx context.Context, categoryID int64, limit int) ([]string, error) {
	return t.pool.TopGenres(ctx, categoryID, int64(limit))
}

// adultFeeds is the recommendation feeds of adult libraries: the trending and upcoming scenes of every stash-box server.
func (p *process) adultFeeds() media.Recommending {
	servers := p.adultService().Servers
	var joined media.JoinedFeeds
	for _, provider := range []string{adult.ProviderStashDB, adult.ProviderThePornDB, adult.ProviderFansDB} {
		server, ok := servers[provider].(adultfeeds.Charts)
		if !ok {
			continue
		}
		label := provider
		if known, found := settings.MetadataProviderByKey(provider); found {
			label = known.Label
		}
		joined = append(joined, adultfeeds.Feeds{Charts: server, Kind: adult.MediaType, Provider: provider, Source: label, Clock: clock.NewSystem()})
	}
	if len(joined) == 0 {
		return nil
	}
	return joined
}

// bookFeeds is the recommendation feeds of a book library: Open Library's and Hardcover's charts, with Audible's catalogue first for audiobooks.
func (p *process) bookFeeds(format book.Format) media.Recommending {
	openLibrary := openlibrary.New(p.providerClient(providerOpenLibrary, nil, httpx.ClientConfig{}))
	joined := media.JoinedFeeds{
		olfeeds.Feeds{Charts: openLibrary, Kind: format.MediaType, Provider: format.Provider(book.ProviderOpenLibrary), Clock: clock.NewSystem()},
		hcfeeds.Feeds{
			Charts: hardcover.New(p.providerClient(providerHardcover, nil, httpx.ClientConfig{}), p.providerKey(settings.BookSourceHardcover)), Kind: format.MediaType,
			WorkProvider: format.Provider(book.ProviderOpenLibrary), HardcoverProvider: format.Provider(book.ProviderHardcover), Clock: clock.NewSystem(),
			Resolve: func(ctx context.Context, isbn string) (string, bool, error) {
				edition, err := openLibrary.ByISBN(ctx, isbn)
				if errors.Is(err, openlibrary.ErrNotFound) {
					return "", false, nil
				}
				return edition.WorkID(), err == nil && edition.WorkID() != "", err
			},
		},
	}
	if format.ByFolder {
		client := p.providerClient(providerAudible, nil, httpx.ClientConfig{})
		return append(media.JoinedFeeds{audiblefeeds.Feeds{Charts: audible.New(client, client, nil), Kind: format.MediaType, Clock: clock.NewSystem()}}, append(joined, p.spokenFeeds(format))...)
	}
	return joined
}

// hardcoverSeries lists a series' books from Hardcover, which answers nothing until a key is stored.
type hardcoverSeries struct{ client hardcover.Client }

// ListSeries implements book.SeriesLister.
func (h hardcoverSeries) ListSeries(ctx context.Context, name string) ([]book.ListedBook, error) {
	found, err := h.client.SeriesBooks(ctx, name)
	listed := make([]book.ListedBook, len(found))
	for index, one := range found {
		listed[index] = book.ListedBook{ID: strconv.FormatInt(one.ID, 10), Title: one.Title, Year: one.Year, Position: one.Position, Language: one.Language}
	}
	return listed, err
}

// topBilledCount is how many of a film's cast Discover knows it by.
const topBilledCount = 5

// topBilledCast is the first billed actors of a film as credits keyed by TMDB's person id.
func topBilledCast(cast []tmdb.MovieCast) []media.Credit {
	billed := slices.SortedFunc(slices.Values(cast), func(a, b tmdb.MovieCast) int { return cmp.Compare(a.Order, b.Order) })
	credits := make([]media.Credit, 0, topBilledCount)
	for _, actor := range billed[:min(topBilledCount, len(billed))] {
		credits = append(credits, media.Credit{Provider: tmdb.KeyPerson, ExternalID: strconv.FormatInt(actor.ID, 10), Name: actor.Name})
	}
	return credits
}

// moreSeriesListers are the catalogs besides Hardcover that list a series by name: Audible, for audiobooks only.
func (p *process) moreSeriesListers(format book.Format, service book.Service) []book.SeriesLister {
	if format.MediaType != book.Audiobook.MediaType || service.Audible == nil {
		return nil
	}
	return []book.SeriesLister{book.AudibleSeries{Source: service.Audible}}
}

// recordPlacedByPart tells the library which types identify a file by attaching it to a part.
func (p *process) recordPlacedByPart(ctx context.Context) error {
	var types []string
	for _, descriptor := range p.media.Descriptors() {
		if placing, ok := media.Capability[media.PlacedByPart](p.media, descriptor.Key); ok {
			types = append(types, placing.PlacedByPart())
		}
	}
	return library.NewUnidentified(p.library).SetPlacedByPart(ctx, types)
}

// registerTypeFacts hands the settings package what the registered types declare, and reads the libraries again so the
// facts apply to what was loaded before the registry existed.
func (p *process) registerTypeFacts(ctx context.Context) error {
	facts := map[string]settings.TypeFacts{}
	for _, descriptor := range p.media.Descriptors() {
		facts[string(descriptor.Key)] = typeFactsOf(descriptor)
	}
	settings.SetTypeFacts(facts)
	return p.cache.Reload(ctx)
}

func (p *process) libraryIdentity() *library.Identity {
	identity := library.NewIdentity(p.library)
	return &identity
}

func typeFactsOf(descriptor media.Descriptor) settings.TypeFacts {
	facts := settings.TypeFacts{
		TargetFamily: descriptor.TargetFamily, VideoKinds: descriptor.VideoKinds,
		PageArchives: descriptor.PageArchives, TargetLabel: descriptor.TargetLabel, KindTargetLabels: map[string]string{},
		MetadataSources: descriptor.MetadataSources, KindMetadataSources: map[string][]string{},
		Providers: descriptor.Providers, ExtraProviders: descriptor.ExtraProviders,
		NoStartingLanguages: descriptor.NoStartingLanguages, TakesSpokenRecordings: descriptor.TakesSpokenRecordings,
	}
	for _, kind := range descriptor.Kinds {
		if kind.TargetLabel != "" {
			facts.KindTargetLabels[kind.Key] = kind.TargetLabel
		}
		if len(kind.MetadataSources) > 0 {
			facts.KindMetadataSources[kind.Key] = kind.MetadataSources
		}
	}
	return facts
}
