package app

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/makearr/Solarr/cmd/solarr/adapters/settingsview"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/scanning/probe"
	"github.com/makearr/Solarr/internal/service/librarycheck"
)

// Default cadences for every registered task (ADR-59), gentler since 2026-09-24 and offset so
// no two land on the same minute; a stored settings.db override replaces them.
const (
	scanScheduleCron               = "0 */6 * * *"   // every 6 hours
	refreshWorksScheduleCron       = "20 * * * *"    // every hour; a running series is due twice a day, 40 a run
	subscriptionExpandScheduleCron = "10 */12 * * *" // every 12 hours
	franchiseExpandScheduleCron    = "25 */12 * * *" // every 12 hours; at most 25 works a run
	franchiseFactsScheduleCron     = "40 * * * *"    // hourly; at most 15 collections a library a run
	franchiseLinkScheduleCron      = "55 */6 * * *"  // every six hours; reads the franchise ids already held
	duplicateWorksScheduleCron     = "*/10 * * * *"  // every ten minutes; reads only works new, changed or due their weekly look
	musicCollectionsScheduleCron   = "50 4 * * *"    // daily; a bulk read of Wikidata and at most 120 MusicBrainz requests
	bookSeriesKeysScheduleCron     = "15 5 * * *"    // daily; one bulk read of Wikidata for the book series
	discoverScheduleCron           = "30 3 * * *"    // daily; reads at most five pages of each enabled feed of each enabled library
	importListScheduleCron         = "35 * * * *"    // hourly; each list runs once its own cadence has passed
	aliasFillScheduleCron          = "5 * * * *"     // hourly; done for good once the backlog is empty
	nameListScheduleCron           = "50 * * * *"    // hourly; each list is read once its own cadence has passed
	arrPullScheduleCron            = "20 * * * *"    // hourly; only connections whose pull is automatic
	prowlarrSyncScheduleCron       = "5 * * * *"     // hourly; only connections whose sync is automatic
	arrPushScheduleCron            = "50 */6 * * *"  // every six hours; people both ways, monitoring back where asked
	picturesScheduleCron           = "10 * * * *"    // hourly; 1,500 series pictures a run until the library's are all kept
	tagWritebackScheduleCron       = "45 * * * *"    // every hour, paced to 2000 files a run
	discographyScheduleCron        = "0 4 * * 1"     // Mondays at 04:00; the provider caches, so only new artists cost requests
	labelLogosScheduleCron         = "25 5 * * *"    // daily; asks only labels never asked, 1,000 a run
	recordingCreditsScheduleCron   = "50 * * * *"    // hourly; 500 releases a run, only libraries with the Navidrome profile
	lyricsScheduleCron             = "35 4 * * *"    // daily; 500 tracks a run, only libraries with lyrics on
	statisticsScheduleCron         = "15 6 * * *"    // daily, after the counters; the statistics page reads what it wrote
	categoryCountsScheduleCron     = "30 5 * * *"    // daily, after database maintenance; only corrects drift
	libraryChecksScheduleCron      = "50 5 * * *"    // daily, after the counters; reads every library's files for duplicates and misplaced works
	freshCountsScheduleCron        = "40 * * * *"    // every hour
	tagCountsScheduleCron          = "45 5 * * *"    // daily; only corrects drift the triggers missed
	similarVideosScheduleCron      = "20 4 * * *"    // every night
	comingOutScheduleCron          = "*/15 * * * *"  // every 15 minutes
	serverFilesScheduleCron        = "30 4 * * *"    // daily at 04:30
	probeScheduleCron              = "0 2 * * *"     // daily at 02:00
	findingsScheduleCron           = "30 4 * * *"    // daily at 04:30
	capacityScheduleCron           = "50 */6 * * *"  // every 6 hours
	reachScheduleCron              = "*/5 * * * *"   // every 5 minutes; a stat and a listing per root
	cacheMaintenanceScheduleCron   = "0 3 * * *"     // daily at 03:00
	downloadWatchScheduleCron      = "*/5 * * * *"   // every 5 minutes
	downloadPollScheduleCron       = "* * * * *"     // every minute, as Lidarr checks its clients
	databaseMaintenanceCron        = "0 4 * * 0"     // Sundays at 04:00, clear of the other nightly tasks
	backupScheduleCron             = "0 1 * * 0"     // Sundays at 01:00 (weekly, asked 2026-09-25)
	backupCleanupScheduleCron      = "30 1 * * 0"    // Sundays at 01:30, after the backup
	recycleBinCleanupScheduleCron  = "30 2 * * *"    // daily at 02:30
	decisionRetentionScheduleCron  = "10 3 * * *"    // daily at 03:10
	historyRetentionScheduleCron   = "20 3 * * *"    // daily at 03:20
	jobRetentionScheduleCron       = "20 3 * * *"    // daily at 03:20
	previewCleanupScheduleCron     = "40 3 * * *"    // daily at 03:40
	refreshPeopleScheduleCron      = "0 5 * * 0"     // Sundays at 05:00, after database maintenance
	planScheduleCron               = "*/5 * * * *"   // every 5 minutes; reads the database only
	cutoffScheduleCron             = "40 2 * * *"    // daily at 02:40, after the probe measured the night's files
	rssScheduleCron                = "*/15 * * * *"  // every 15 minutes, as Lidarr's RSS Sync
	huntTaskKey                    = "hunt"
	huntScheduleCron               = "*/15 * * * *" // every 15 minutes, each run a quarter of the hourly budget
	crossoverPassScheduleCron      = "10 5 * * *"   // daily at 05:10, after the night's refreshes
	universePassScheduleCron       = "40 4 * * *"   // daily; one bulk read of Wikidata for the whole film library
	franchisePassScheduleCron      = "20 */4 * * *" // every four hours; 60 series a run, Wikidata asks for polite use
	bridgeScheduleCron             = "50 3 * * *"   // daily at 03:50; 300 people a run, after the night's refreshes
	identifyRetryScheduleCron      = "30 5 * * *"   // daily at 05:30: providers learn new series and fix old data overnight
	outageRetryScheduleCron        = "*/5 * * * *"  // every 5 minutes; does nothing unless a provider came back
	importRetryScheduleCron        = "*/30 * * * *" // twice an hour; a full disk or an offline root is not fixed in a minute
	tvTitleRenameScheduleCron      = "25 */6 * * *" // every 6 hours; a TBA title is usually filled within a day
	automaticRenameScheduleCron    = "35 3 * * *"   // daily at 03:35; a naming change reaches the files overnight
)

// buildTaskRegistry declares every periodic action this process has (ADR-59), in the order a
// startup run enqueues them.
func (p *process) buildTaskRegistry() *jobs.TaskRegistry {
	registry := jobs.NewTaskRegistry()
	registry.MustRegister(jobs.Task{
		Key: "scan", Name: "Library scan", DefaultCadence: scanScheduleCron,
		Tier: string(settings.TierNormal), Category: jobs.CategoryLibrary, Startup: jobs.StartupOn,
		Enqueue: p.enqueueLibraryScans, RunFull: p.enqueueFullLibraryScans, EnqueueManual: p.enqueueManualLibraryScans,
	})
	registry.MustRegister(jobs.Task{
		Key: "refresh_works", Name: "Refresh works", DefaultCadence: refreshWorksScheduleCron,
		Tier: string(settings.TierNormal), Category: jobs.CategoryMetadata, Startup: jobs.StartupOn,
		Enqueue: p.passEnqueue(media.PassWorks, false), EnqueueManual: p.passEnqueue(media.PassWorks, true),
	})
	registry.MustRegister(jobs.Task{
		Key: "refresh_people", Name: "Refresh people", DefaultCadence: refreshPeopleScheduleCron,
		Tier: string(settings.TierNormal), Category: jobs.CategoryMetadata,
		Enqueue: p.passEnqueue(media.PassPeople, false), EnqueueManual: p.passEnqueue(media.PassPeople, true),
	})
	registry.MustRegister(jobs.Task{
		Key: "pictures", Name: "Fetch pictures", DefaultCadence: picturesScheduleCron,
		Tier: string(settings.TierAdvanced), Category: jobs.CategoryMetadata, Startup: jobs.StartupOn,
		Enqueue: p.passEnqueue(media.PassPictures, false), EnqueueManual: p.passEnqueue(media.PassPictures, true),
	})
	registry.MustRegister(p.identifyRetryTask())
	registry.MustRegister(p.outageRetryTask())
	registry.MustRegister(p.importRetryTask())
	registry.MustRegister(p.tvTitleRenameTask())
	registry.MustRegister(p.imdbTask())
	registry.MustRegister(p.automaticRenameTask())
	registry.MustRegister(p.peopleConvergeTask())
	registry.MustRegister(p.organisationLogosTask())
	registry.MustRegister(p.orphanTask())
	registry.MustRegister(p.subtitlesTask())
	registry.MustRegister(p.coverShardTask())
	registry.MustRegister(jobs.Task{
		Key: "tv_crossovers", Name: "Find crossover episodes", DefaultCadence: crossoverPassScheduleCron,
		Tier: string(settings.TierAdvanced), Category: jobs.CategoryLibrary, Startup: jobs.StartupOn,
		Enqueue: p.enqueueCrossoverPass,
	})
	registry.MustRegister(jobs.Task{
		Key: "tv_franchises", Name: "Find the franchises series belong to", DefaultCadence: franchisePassScheduleCron,
		Tier: string(settings.TierAdvanced), Category: jobs.CategoryMetadata, Startup: jobs.StartupOn,
		Enqueue: p.enqueueFranchisePass,
	})
	registry.MustRegister(jobs.Task{
		Key: "movie_universes", Name: "Group films into franchises and universes", DefaultCadence: universePassScheduleCron,
		Tier: string(settings.TierAdvanced), Category: jobs.CategoryMetadata, Startup: jobs.StartupOn,
		Enqueue: p.enqueueUniversePass,
	})
	registry.MustRegister(jobs.Task{
		Key: "music_collections", Name: "Find the series and franchises albums belong to", DefaultCadence: musicCollectionsScheduleCron,
		Tier: string(settings.TierAdvanced), Category: jobs.CategoryMetadata, Startup: jobs.StartupOn,
		Enqueue: p.enqueueMusicCollections,
	})
	registry.MustRegister(jobs.Task{
		Key: "book_series_keys", Name: "Find the franchises book series belong to", DefaultCadence: bookSeriesKeysScheduleCron,
		Tier: string(settings.TierAdvanced), Category: jobs.CategoryMetadata, Startup: jobs.StartupOn,
		Enqueue: p.enqueueBookSeriesKeys,
	})
	registry.MustRegister(jobs.Task{
		Key: "people_bridge", Name: "Match people across libraries", DefaultCadence: bridgeScheduleCron,
		Tier: string(settings.TierAdvanced), Category: jobs.CategoryMetadata, Enqueue: p.enqueueBridge,
	})
	registry.MustRegister(jobs.Task{
		Key: "subscription_expand", Name: "Add the works of followed people", DefaultCadence: subscriptionExpandScheduleCron,
		Tier: string(settings.TierAdvanced), Category: jobs.CategoryMetadata, Startup: jobs.StartupOn,
		Enqueue: p.enqueueFollowSweep,
	})
	registry.MustRegister(jobs.Task{
		Key: "franchise_expand", Name: "Add the new works of monitored franchises", DefaultCadence: franchiseExpandScheduleCron,
		Tier: string(settings.TierAdvanced), Category: jobs.CategoryMetadata, Startup: jobs.StartupOn,
		Enqueue: p.enqueueFranchiseExpand,
	})
	registry.MustRegister(jobs.Task{
		Key: "franchise_facts", Name: "Fill in collection pictures and counts", DefaultCadence: franchiseFactsScheduleCron,
		Tier: string(settings.TierAdvanced), Category: jobs.CategoryMetadata, Startup: jobs.StartupOn,
		Enqueue: p.enqueueFranchiseFacts,
	})
	registry.MustRegister(jobs.Task{
		Key: "franchise_link", Name: "Link the collections of different libraries", DefaultCadence: franchiseLinkScheduleCron,
		Tier: string(settings.TierAdvanced), Category: jobs.CategoryMetadata, Startup: jobs.StartupOn,
		Enqueue: p.enqueueFranchiseLink,
	})
	registry.MustRegister(jobs.Task{
		Key: "duplicate_works", Name: "Merge works listed twice", DefaultCadence: duplicateWorksScheduleCron,
		Tier: string(settings.TierAdvanced), Category: jobs.CategoryMetadata, Startup: jobs.StartupOn,
		Enqueue: p.enqueueDuplicateWorks,
	})
	registry.MustRegister(jobs.Task{
		Key: "import_lists", Name: "Add what import lists name", DefaultCadence: importListScheduleCron,
		Tier: string(settings.TierAdvanced), Category: jobs.CategoryMetadata, Enqueue: p.enqueueImportListSync,
	})
	registry.MustRegister(jobs.Task{
		Key: "name_lists", Name: "Read the alias and block lists", DefaultCadence: nameListScheduleCron,
		Tier: string(settings.TierAdvanced), Category: jobs.CategoryMetadata, Enqueue: p.enqueueNameLists,
	})
	registry.MustRegister(jobs.Task{
		Key: "alias_fill", Name: "Read other names of titles already in the library", DefaultCadence: aliasFillScheduleCron,
		Tier: string(settings.TierAdvanced), Category: jobs.CategoryMetadata, Startup: jobs.StartupOn, Enqueue: p.enqueueAliasFill,
	})
	registry.MustRegister(jobs.Task{
		Key: "discover_refresh", Name: "Refresh recommendations", DefaultCadence: discoverScheduleCron,
		Tier: string(settings.TierNormal), Category: jobs.CategoryMetadata, Enqueue: p.enqueueDiscoverRefresh,
	})
	registry.MustRegister(jobs.Task{
		Key: "prowlarr_sync", Name: "Sync Prowlarr indexers", DefaultCadence: prowlarrSyncScheduleCron,
		Tier: string(settings.TierNormal), Category: jobs.CategoryMetadata, Enqueue: p.enqueueProwlarrSync,
	})
	registry.MustRegister(jobs.Task{
		Key: "arr_pull", Name: "Pull from the *Arrs", DefaultCadence: arrPullScheduleCron,
		Tier: string(settings.TierNormal), Category: jobs.CategoryMetadata, Enqueue: p.enqueueArrPull,
	})
	registry.MustRegister(jobs.Task{
		Key: "arr_push", Name: "Keep monitoring in step with the *Arrs", DefaultCadence: arrPushScheduleCron,
		Tier: string(settings.TierAdvanced), Category: jobs.CategoryMetadata, Enqueue: p.enqueueArrPush,
	})
	registry.MustRegister(jobs.Task{
		Key: "transcode", Name: "Transcode library files", DefaultCadence: transcodeScheduleCron,
		Tier: string(settings.TierNormal), Category: jobs.CategoryLibrary, Startup: jobs.StartupOn,
		Enqueue: p.enqueueTranscode,
	})
	registry.MustRegister(jobs.Task{
		Key: "tag_writeback", Name: "Write tags into files", DefaultCadence: tagWritebackScheduleCron,
		Tier: string(settings.TierAdvanced), Category: jobs.CategoryLibrary, Startup: jobs.StartupOn,
		Enqueue: p.enqueueTagWriteback,
	})
	registry.MustRegister(jobs.Task{
		Key: "recording_credits", Name: "Fetch recording credits and names", DefaultCadence: recordingCreditsScheduleCron,
		Tier: string(settings.TierAdvanced), Category: jobs.CategoryMetadata, Startup: jobs.StartupOff,
		Enqueue: p.enqueueRecordingCredits,
	})
	registry.MustRegister(jobs.Task{
		Key: "category_counts", Name: "Category counters", DefaultCadence: categoryCountsScheduleCron,
		Tier: string(settings.TierAdvanced), Category: jobs.CategoryStatistics, Startup: jobs.StartupOn,
		Enqueue: p.enqueueCategoryCounts,
	})
	registry.MustRegister(jobs.Task{
		Key: "library_checks", Name: "Library check figures", DefaultCadence: libraryChecksScheduleCron, JobType: ruleFiguresJobType,
		Tier: string(settings.TierAdvanced), Category: jobs.CategoryStatistics, Startup: jobs.StartupOff,
		Enqueue: p.enqueueRuleFigures,
	})
	registry.MustRegister(jobs.Task{
		Key: "discography_coverage", Name: "Compare discographies", DefaultCadence: discographyScheduleCron,
		Tier: string(settings.TierAdvanced), Category: jobs.CategoryMetadata, Startup: jobs.StartupOn,
		Enqueue: p.enqueueDiscographyCoverage,
	})
	registry.MustRegister(jobs.Task{
		Key: "label_logos", Name: "Find label logos", DefaultCadence: labelLogosScheduleCron,
		Tier: string(settings.TierAdvanced), Category: jobs.CategoryMetadata, Startup: jobs.StartupOn,
		Enqueue: p.enqueueLabelLogos,
	})
	registry.MustRegister(jobs.Task{
		Key: "lyrics", Name: "Write lyrics beside tracks", DefaultCadence: lyricsScheduleCron,
		Tier: string(settings.TierAdvanced), Category: jobs.CategoryLibrary, Startup: jobs.StartupOff,
		Enqueue: p.enqueueLyrics,
	})
	registry.MustRegister(jobs.Task{
		Key: "statistics", Name: "Statistics", DefaultCadence: statisticsScheduleCron,
		Tier: string(settings.TierAdvanced), Category: jobs.CategoryStatistics, Startup: jobs.StartupOn,
		Enqueue: p.enqueueStatistics,
	})
	registry.MustRegister(jobs.Task{
		Key: "fresh_counts", Name: "Fresh works counter", DefaultCadence: freshCountsScheduleCron,
		Tier: string(settings.TierAdvanced), Category: jobs.CategoryStatistics, Startup: jobs.StartupOn,
		Enqueue: p.enqueueFreshCounts,
	})
	registry.MustRegister(jobs.Task{
		Key: "tag_counts", Name: "Tag counts", DefaultCadence: tagCountsScheduleCron,
		Tier: string(settings.TierAdvanced), Category: jobs.CategoryStatistics, Startup: jobs.StartupOff,
		Enqueue: p.enqueueTagCounts,
	})
	registry.MustRegister(jobs.Task{
		Key: "similar_videos", Name: "Compare videos that look alike", DefaultCadence: similarVideosScheduleCron,
		Tier: string(settings.TierAdvanced), Category: jobs.CategoryLibrary,
		Enqueue: p.enqueueSimilarVideos,
	})
	registry.MustRegister(jobs.Task{
		Key: "coming_out", Name: "Count what has come out", DefaultCadence: comingOutScheduleCron,
		Tier: string(settings.TierAdvanced), Category: jobs.CategoryLibrary, Startup: jobs.StartupOn,
		Enqueue: p.enqueueComingOut,
	})
	registry.MustRegister(jobs.Task{
		Key: "media_server_push", Name: "Tell media servers about new files", DefaultCadence: mediaServerPushScheduleCron,
		Tier: string(settings.TierAdvanced), Category: jobs.CategoryLibrary, Startup: jobs.StartupOn,
		Enqueue: p.enqueueMediaServerPushes,
	})
	registry.MustRegister(jobs.Task{
		Key: "federation_presence", Name: "Check paired instances", DefaultCadence: federationPresenceScheduleCron,
		Tier: string(settings.TierAdvanced), Category: jobs.CategoryMaintenance, Startup: jobs.StartupOn,
		Enqueue: p.enqueueFederationPresence,
	})
	registry.MustRegister(jobs.Task{
		Key: "federation_sync", Name: "Sync with paired instances", DefaultCadence: peerSyncScheduleCron,
		Tier: string(settings.TierAdvanced), Category: jobs.CategoryMaintenance, Startup: jobs.StartupOn,
		Enqueue: p.enqueuePeerSync,
	})
	registry.MustRegister(jobs.Task{
		Key: "cold_storage", Name: "Cold storage", DefaultCadence: coldScheduleCron,
		Tier: string(settings.TierAdvanced), Category: jobs.CategoryMaintenance, Startup: jobs.StartupOff,
		Enqueue: p.enqueueCold,
	})
	registry.MustRegister(jobs.Task{
		Key: "provider_order", Name: "Apply metadata provider order", DefaultCadence: providerOrderScheduleCron,
		Tier: string(settings.TierAdvanced), Category: jobs.CategoryMaintenance, Startup: jobs.StartupOn,
		Enqueue: p.enqueueProviderOrder,
	})
	registry.MustRegister(jobs.Task{
		Key: "webhook_deliver", Name: "Send webhooks", DefaultCadence: webhookDeliverScheduleCron,
		Tier: string(settings.TierAdvanced), Category: jobs.CategoryLibrary, Startup: jobs.StartupOn,
		Enqueue: p.enqueueWebhookDelivery,
	})
	registry.MustRegister(jobs.Task{
		Key: "media_server_playback", Name: "Read what media server users watched", DefaultCadence: mediaServerPlaybackScheduleCron,
		Tier: string(settings.TierAdvanced), Category: jobs.CategoryLibrary, Startup: jobs.StartupOn,
		Enqueue: p.enqueueMediaServerPlayback,
	})
	registry.MustRegister(jobs.Task{
		Key: "media_server_files", Name: "Write Jellyfin and Kodi files", DefaultCadence: serverFilesScheduleCron,
		Tier: string(settings.TierAdvanced), Category: jobs.CategoryLibrary, Startup: jobs.StartupOff,
		Enqueue: p.enqueueServerFiles,
	})
	registry.MustRegister(jobs.Task{
		Key: "probe", Name: "Attribute probe", DefaultCadence: probeScheduleCron, JobType: probe.JobType,
		Tier: string(settings.TierNormal), Category: jobs.CategoryLibrary, Startup: jobs.StartupOn,
		Enqueue: p.enqueueProbe,
	})
	registry.MustRegister(jobs.Task{
		Key: "library_problems", Name: "Look for library problems", DefaultCadence: findingsScheduleCron, JobType: librarycheck.EvaluateJobType,
		Tier: string(settings.TierNormal), Category: jobs.CategoryLibrary, Startup: jobs.StartupOff,
		Enqueue: p.enqueueLibraryChecks,
	})
	registry.MustRegister(jobs.Task{
		Key: "capacity", Name: "Root folder capacity", DefaultCadence: capacityScheduleCron,
		Tier: string(settings.TierAdvanced), Category: jobs.CategoryStatistics, Startup: jobs.StartupOn,
		Enqueue: p.enqueueCapacity,
	})
	registry.MustRegister(jobs.Task{
		Key: "reach", Name: "Root folder reachability", DefaultCadence: reachScheduleCron,
		Tier: string(settings.TierAdvanced), Category: jobs.CategoryMaintenance, Startup: jobs.StartupOn,
		Enqueue: p.enqueueReach,
	})
	registry.MustRegister(jobs.Task{
		Key: "cache_maintenance", Name: "Cache maintenance", DefaultCadence: cacheMaintenanceScheduleCron,
		Tier: string(settings.TierAdvanced), Category: jobs.CategoryMaintenance, Startup: jobs.StartupOn,
		Enqueue: p.enqueueCacheMaintenance,
	})
	registry.MustRegister(jobs.Task{
		Key: "download_watch", Name: "Download folder watch", DefaultCadence: downloadWatchScheduleCron,
		Tier: string(settings.TierNormal), Category: jobs.CategoryDownloads, Startup: jobs.StartupOff,
		Enqueue: p.enqueueDownloadWatch,
	})
	registry.MustRegister(jobs.Task{
		Key: "download_poll", Name: "Check downloads", DefaultCadence: downloadPollScheduleCron,
		Tier: string(settings.TierAdvanced), Category: jobs.CategoryDownloads, Startup: jobs.StartupOn,
		Enqueue: p.enqueuePoll,
	})
	registry.MustRegister(jobs.Task{
		Key: "plan", Name: "Plan what is wanted", DefaultCadence: planScheduleCron,
		Tier: string(settings.TierAdvanced), Category: jobs.CategoryDownloads, Startup: jobs.StartupOn,
		Enqueue: p.enqueuePlan,
	})
	registry.MustRegister(jobs.Task{
		Key: "cutoff", Name: "Check quality cutoff", DefaultCadence: cutoffScheduleCron,
		Tier: string(settings.TierAdvanced), Category: jobs.CategoryLibrary, Startup: jobs.StartupOn,
		Enqueue: p.enqueueCutoff,
	})
	registry.MustRegister(jobs.Task{
		Key: "rss", Name: "RSS sync", DefaultCadence: rssScheduleCron,
		Tier: string(settings.TierNormal), Category: jobs.CategoryDownloads, Startup: jobs.StartupOff,
		Enqueue: p.enqueueRSS,
	})
	registry.MustRegister(jobs.Task{
		Key: huntTaskKey, Name: "Search for what is missing", DefaultCadence: huntScheduleCron,
		Tier: string(settings.TierNormal), Category: jobs.CategoryDownloads, Startup: jobs.StartupOff,
		Enqueue: p.enqueueHunt,
	})
	registry.MustRegister(jobs.Task{
		Key: "database_maintenance", Name: "Database maintenance", DefaultCadence: databaseMaintenanceCron,
		Tier: string(settings.TierNormal), Category: jobs.CategoryMaintenance, Enqueue: p.enqueueDatabaseMaintenance,
		StartupDelay: heavyStartupDelay,
	})
	registry.MustRegister(jobs.Task{
		Key: "backup", Name: "Backup", DefaultCadence: backupScheduleCron,
		Tier: string(settings.TierNormal), Category: jobs.CategoryMaintenance, Enqueue: p.enqueueBackup,
		StartupDelay: heavyStartupDelay,
	})
	registry.MustRegister(jobs.Task{
		Key: "recycle_bin_cleanup", Name: "Clean recycling bin", DefaultCadence: recycleBinCleanupScheduleCron,
		Tier: string(settings.TierNormal), Category: jobs.CategoryMaintenance, Enqueue: p.enqueueRecycleBinCleanup,
	})
	registry.MustRegister(jobs.Task{
		Key: "decision_retention", Name: "Clean old search results", DefaultCadence: decisionRetentionScheduleCron,
		Tier: string(settings.TierAdvanced), Category: jobs.CategoryMaintenance, Enqueue: p.enqueueDecisionRetention,
	})
	registry.MustRegister(jobs.Task{
		Key: "history_retention", Name: "Clean old import history", DefaultCadence: historyRetentionScheduleCron,
		Tier: string(settings.TierAdvanced), Category: jobs.CategoryMaintenance, Enqueue: p.enqueueHistoryRetention,
	})
	registry.MustRegister(jobs.Task{
		Key: "job_retention", Name: "Clean old jobs", DefaultCadence: jobRetentionScheduleCron,
		Tier: string(settings.TierAdvanced), Category: jobs.CategoryMaintenance, Enqueue: p.enqueueJobRetention,
	})
	registry.MustRegister(jobs.Task{
		Key: "preview_cleanup", Name: "Remove previews of deleted files", DefaultCadence: previewCleanupScheduleCron,
		Tier: string(settings.TierAdvanced), Category: jobs.CategoryMaintenance, Enqueue: p.enqueuePreviewCleanup,
	})
	registry.MustRegister(jobs.Task{
		Key: "backup_cleanup", Name: "Clean old backups", DefaultCadence: backupCleanupScheduleCron,
		Tier: string(settings.TierNormal), Category: jobs.CategoryMaintenance, Enqueue: p.enqueueBackupCleanup,
	})
	return registry
}

// heavyStartupDelay lets the process settle before a startup run of database maintenance or a backup.
const heavyStartupDelay = 5 * time.Minute

// startSchedulers drives one TaskRunner per registered task on its own goroutine, so one misbehaving task (an invalid override falls back in resolveSchedule) never affects another.
func (p *process) startSchedulers(ctx context.Context) {
	wall := clock.NewSystem()
	source := settingsview.ScheduleSource{Cache: p.cache}

	p.taskRegistry = p.buildTaskRegistry()
	p.scheduleStates = jobs.NewScheduleStates(p.jobs)
	p.taskRunners = make(map[string]*jobs.TaskRunner)

	for _, task := range p.taskRegistry.InRegistrationOrder() {
		runner := jobs.NewTaskRunner(task, source, p.scheduleStates, wall, p.logger)
		runner.UsePauses(p.pauses)
		if task.JobType != "" {
			p.queue.OwnType(task.JobType, task.Key)
		}
		p.taskRunners[task.Key] = runner
		if task.StartupDelay > 0 {
			go runner.Startup(ctx)
		} else {
			runner.Startup(ctx)
		}
		go runner.Run(ctx)
	}
	p.logger.Info("schedulers started", slog.Int("tasks", len(p.taskRunners)))
}

// passEnqueue starts one metadata pass in every media type that has it, as one task: duplicate only when every type's
// pass was already on its way, every type's error joined.
func (p *process) passEnqueue(pass media.Pass, manual bool) func(context.Context) (jobs.EnqueueResult, error) {
	return func(ctx context.Context) (jobs.EnqueueResult, error) {
		var errs []error
		started, duplicates := 0, 0
		for _, descriptor := range p.media.Descriptors() {
			enriching, ok := media.Capability[media.Enriching](p.media, descriptor.Key)
			if !ok {
				continue
			}
			ran, duplicate, err := enriching.StartPass(ctx, pass, manual)
			if err != nil {
				p.logger.Warn("start metadata pass", slog.String("pass", string(pass)), slog.String("media_type", string(descriptor.Key)), slog.Any("error", err))
				errs = append(errs, err)
				continue
			}
			if ran {
				started++
			}
			if ran && duplicate {
				duplicates++
			}
		}
		return jobs.EnqueueResult{Duplicate: started > 0 && duplicates == started}, errors.Join(errs...)
	}
}
