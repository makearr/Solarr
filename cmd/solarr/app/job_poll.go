package app

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/makearr/Solarr/cmd/solarr/adapters/connect"
	"github.com/makearr/Solarr/internal/acquiring/plan"
	"github.com/makearr/Solarr/internal/acquiring/poll"
	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/statistics"
	"github.com/makearr/Solarr/internal/importing/importjob"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// registerPollJob wires M1b's download poll: sent downloads followed to imported and cleaned.
func (p *process) registerPollJob(registry *jobs.Registry, executor *jobs.Executor) error {
	if err := registry.Register(poll.Definition); err != nil {
		return err
	}
	executor.Handle(poll.JobType, p.pollJob())
	return nil
}

// pollJob is the download poll; the Downloads queue reads and removes through the same one.
func (p *process) pollJob() *poll.Job {
	return poll.NewJob(poll.Config{
		Acquisitions: library.NewAcquisitions(p.library), Sessions: library.NewImportSessions(p.library),
		ImportRunning: p.importRunningFor,
		Blocklist:     library.NewBlocklistStore(p.library), FS: p.fsys,
		Clients: p.pollClients, DownloadFolders: p.pollDownloadFolders,
		MayRetry: p.mayRetryDownloads,
		Import:   p.importAcquisition, Search: p.searchAgain, History: p.recordDownloadHistory, Failed: p.recordWebhookFailure,
		SendHeld: p.sendHeld, BlocklistDuplicates: func() bool { return p.cache.Snapshot().ImportDuplicateBlocklist() }, Imported: p.afterDownloadImported, Wanted: p.wantedAlbum, Postpone: p.postponeSearch, Title: p.workTitle, Speed: p.recordDownloadSpeed,
		Physical: library.NewPhysical(p.library), LibraryRoots: p.libraryRootPaths, Recycle: p.recycleSourceArchive, Clock: clock.NewSystem(), Logger: p.logger,
	})
}

// mayRetryDownloads is false in safe mode and while the mode pauses downloads.
func (p *process) mayRetryDownloads() bool {
	return !p.config.SafeMode && !p.solarrMode().DownloadsPaused()
}

// libraryRootPaths are the library root folders by id.
func (p *process) libraryRootPaths(context.Context) (map[int64]string, error) {
	roots := map[int64]string{}
	for _, root := range p.cache.Snapshot().RootFolders() {
		roots[root.ID] = root.Path
	}
	return roots, nil
}

// sendHeld sends held releases to clients with room again (ADR-57's HELD, section 10.5).
func (p *process) sendHeld(ctx context.Context) error {
	var failures []error
	sent := 0
	// Each media type sends its own held releases, under its own client category.
	for _, mediaType := range p.cache.Snapshot().CategoryMediaTypes() {
		count, err := p.dispatchOf(mediaType).SendHeld(ctx, clock.NewSystem().Now())
		sent += count
		failures = append(failures, err)
	}
	if sent > 0 {
		p.logger.Info("held releases sent", slog.Int("sent", sent))
	}
	return errors.Join(failures...)
}

func (p *process) enqueuePoll(ctx context.Context) (jobs.EnqueueResult, error) {
	return p.queue.Enqueue(ctx, jobs.Request{
		Type: poll.JobType, ActionKey: string(poll.JobType), Priority: jobs.PriorityNormal, Payload: []byte("{}"),
	})
}

// pollClients answers every download connection with its options, fresh each poll; a disabled one is still followed
// so what it already holds finishes (disabling only stops new sends).
func (p *process) pollClients(ctx context.Context) (map[int64]poll.Client, error) {
	configured, err := p.cache.Downloaders(ctx)
	if err != nil {
		return nil, err
	}
	factory := p.downloaderClientFactory()
	clients := make(map[int64]poll.Client, len(configured))
	for _, downloader := range configured {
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
		options := downloader.Options()
		seedRatio, seedMinutes, seedHardStop := downloader.SeedGoal()
		clients[downloader.ID] = poll.Client{
			Name:            downloader.Name,
			Client:          client,
			Disabled:        !downloader.Enabled,
			RemoveCompleted: options.RemovesCompleted(),
			SeedRatio:       seedRatio, SeedMinutes: seedMinutes, SeedBoth: options.SeedBoth, MaxSeedMinutes: seedHardStop,
			LocalPath: options.LocalPathFor,
			Stall:     pollStallRules(options.StallRules()),
		}
	}
	return clients, nil
}

// pollDownloadFolders are the configured download folders and every client's mapped local path.
func (p *process) pollDownloadFolders(ctx context.Context) ([]string, error) {
	folders, err := p.cache.DownloadFolders(ctx)
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(folders))
	for _, folder := range folders {
		paths = append(paths, folder.Path)
	}
	downloaders, err := p.cache.Downloaders(ctx)
	if err != nil {
		return nil, err
	}
	for _, downloader := range downloaders {
		if local := downloader.Options().LocalPath; local != "" {
			paths = append(paths, local)
		}
	}
	return paths, nil
}

// importAcquisition starts the targeted import of one finished download into its album's library.
func (p *process) importAcquisition(ctx context.Context, acquisition library.Acquisition, localPath string, only []string) error {
	payload := importjob.Payload{SourcePath: localPath, Origin: library.ImportOriginAcquisition, AcquisitionID: &acquisition.ID, Only: only}
	if acquisition.DesiredItemID != nil {
		item, err := library.NewDesired(p.library).Get(ctx, *acquisition.DesiredItemID)
		if err != nil {
			return err
		}
		payload.CategoryID = &item.CategoryID
	}
	result, err := importjob.Enqueue(ctx, p.queue, payload)
	if err == nil && result.Duplicate {
		p.logger.Debug("download import already queued", slog.Int64("acquisition_id", acquisition.ID), slog.String("source_path", localPath))
	}
	return err
}

// searchAgain searches a desired item after its download failed and sends the best release left,
// Lidarr's "Redownload Failed"; the failed one is blocklisted by then.
func (p *process) searchAgain(ctx context.Context, desiredItemID int64) error {
	if err := library.NewDesired(p.library).RecordDownloadFailed(ctx, desiredItemID); err != nil {
		p.logger.Warn("failed download not recorded on the hunt queue", slog.Int64("desired_item_id", desiredItemID), slog.Any("error", err))
	}
	item, err := library.NewDesired(p.library).Get(ctx, desiredItemID)
	if err != nil {
		return err
	}
	if item.Monitored == 0 {
		return nil
	}
	category, found := p.cache.Snapshot().Category(item.CategoryID)
	if !found {
		return nil
	}
	hunting, ok := media.Capability[media.Hunting](p.media, media.Key(category.MediaType))
	if !ok {
		return nil
	}
	_, err = hunting.HuntSearch(ctx, desiredItemID)
	return err
}

// postponeSearch records a failed download on the hunt queue and leaves the item to the planner until its backoff ends.
func (p *process) postponeSearch(ctx context.Context, desiredItemID, failures int64) error {
	if err := library.NewDesired(p.library).RecordDownloadFailed(ctx, desiredItemID); err != nil {
		return err
	}
	until := clock.NewSystem().Now().Add(plan.AfterFailureDelay(failures))
	return library.NewHunt(p.library).Postpone(ctx, desiredItemID, until.Unix())
}

// pollStallRules is a client's stall cleanup as the poll takes it.
func pollStallRules(rules settings.StallRules) poll.StallRules {
	return poll.StallRules{
		Enabled: rules.Enabled, Strikes: rules.Strikes, Check: rules.Check, NoProgress: rules.NoProgress,
		IgnoreAboveBytes: rules.IgnoreAboveBytes,
	}
}

// downloadSpeedWindow is how far back the Clients page averages.
const downloadSpeedWindow = 30 * 24 * time.Hour

// recordDownloadSpeed logs how long a client took over a download; a failure is only logged.
func (p *process) recordDownloadSpeed(ctx context.Context, downloaderID, sizeBytes, seconds int64) {
	if err := statistics.NewDownloadSpeeds(p.statistics).Record(ctx, downloaderID, sizeBytes, seconds, clock.NewSystem().Now()); err != nil {
		p.logger.Warn("download speed not recorded", slog.Int64("downloader_id", downloaderID), slog.Any("error", err))
	}
}

// downloaderSpeeds answers each client's average over the last 30 days for the Clients page.
func (p *process) downloaderSpeeds(ctx context.Context) ([]apiserver.DownloaderSpeedView, error) {
	speeds, err := statistics.NewDownloadSpeeds(p.statistics).ByClient(ctx, clock.NewSystem().Now().Add(-downloadSpeedWindow))
	if err != nil {
		return nil, err
	}
	views := make([]apiserver.DownloaderSpeedView, len(speeds))
	for i, speed := range speeds {
		views[i] = apiserver.DownloaderSpeedView{
			DownloaderID: speed.DownloaderID, Downloads: speed.Downloads, SizeBytes: speed.SizeBytes, BytesPerSecond: speed.BytesPerSecond(),
		}
	}
	return views, nil
}

func (p *process) workTitle(ctx context.Context, workID int64) string {
	title, err := library.NewWorks(p.library).TitleOf(ctx, workID)
	if err != nil {
		return ""
	}
	return title
}
