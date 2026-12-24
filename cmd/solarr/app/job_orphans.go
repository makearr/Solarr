package app

import (
	"context"
	"log/slog"
	"path"
	"slices"

	"github.com/makearr/Solarr/cmd/solarr/adapters/connect"
	"github.com/makearr/Solarr/cmd/solarr/adapters/settingsview"
	"github.com/makearr/Solarr/internal/acquiring/orphans"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// orphanScheduleCron is daily, when downloads and imports are least likely to be under way.
const orphanScheduleCron = "20 4 * * *"

func (p *process) registerOrphanJob(registry *jobs.Registry, executor *jobs.Executor) error {
	if err := registry.Register(orphans.Definition); err != nil {
		return err
	}
	executor.Handle(orphans.JobType, p.orphanJob())
	return nil
}

// orphanJob never runs in safe mode: a copied database names the live instance's download folders.
func (p *process) orphanJob() jobs.Handler {
	return p.unlessSafe(orphans.Job{
		Finder: p.orphanFinder(), Enabled: func() bool { return p.cache.Snapshot().OrphanCleanup() }, Logger: p.logger,
	})
}

func (p *process) orphanTask() jobs.Task {
	return jobs.Task{
		Key: "download_cleanup", Name: "Clean up unclaimed downloads", DefaultCadence: orphanScheduleCron,
		Tier: string(settings.TierAdvanced), Category: jobs.CategoryLibrary, Startup: jobs.StartupOff, JobType: orphans.JobType,
		Enqueue: func(ctx context.Context) (jobs.EnqueueResult, error) { return orphans.Enqueue(ctx, p.queue) },
	}
}

func (p *process) orphanFinder() orphans.Finder {
	return orphans.Finder{Config: orphans.Config{
		Clients: p.orphanClients, DownloadFolders: p.manualDownloadFolders, References: p.orphanReferences, Pending: p.orphanPending,
		LibraryRoots: func(context.Context) ([]string, error) {
			var roots []string
			for _, root := range p.cache.Snapshot().RootFolders() {
				roots = append(roots, root.Path)
			}
			return roots, nil
		},
		Ignored: func() []string { return p.cache.Snapshot().OrphanIgnored() },
		Recycle: p.recycleUnclaimed, FS: p.fsys, Clock: clock.NewSystem(),
	}}
}

// orphanClients are every configured download client, disabled ones too: their items still claim files.
func (p *process) orphanClients(ctx context.Context) ([]orphans.Client, error) {
	configured, err := p.cache.Downloaders(ctx)
	if err != nil {
		return nil, err
	}
	factory := p.downloaderClientFactory()
	mediaTypes := p.cache.Snapshot().CategoryMediaTypes()
	out := make([]orphans.Client, 0, len(configured))
	for _, downloader := range configured {
		options := downloader.Options()
		client := orphans.Client{Name: downloader.Name, Local: options.LocalPathFor}
		if options.RemotePath != "" && options.LocalPath != "" {
			client.MappedRoot = path.Clean(options.LocalPath)
		}
		for _, mediaType := range mediaTypes {
			if category := options.CategoryFor(mediaType); !slices.Contains(client.Categories, category) {
				client.Categories = append(client.Categories, category)
			}
		}
		credentials, err := p.cache.DecryptedDownloaderCredentials(ctx, downloader.ID)
		if err != nil {
			p.logger.Warn("a download client's credentials cannot be read", slog.Int64("downloader_id", downloader.ID), slog.Any("error", err))
		} else if source, known := connect.NewDownloadClient(downloader.Impl,
			connect.DownloadClientDeps{HTTP: factory(downloader.ID, downloader.BaseURL), FS: p.fsys, Clock: clock.NewSystem(), Blackholes: &p.blackholes, Peers: &p.peers},
			connect.DownloadConnection(downloader.BaseURL, credentials.Reveal(), options)); known {
			client.Source = source
		}
		out = append(out, client)
	}
	return out, nil
}

// manualDownloadFolders are the folders a person added for import.
func (p *process) manualDownloadFolders(ctx context.Context) ([]string, error) {
	folders, err := p.cache.DownloadFolders(ctx)
	if err != nil {
		return nil, err
	}
	paths := make([]string, len(folders))
	for i, folder := range folders {
		paths[i] = folder.Path
	}
	return paths, nil
}

// orphanPending are the folders of downloads on their way and of imports not finished or waiting in Review.
func (p *process) orphanPending(ctx context.Context) ([]string, error) {
	pending, err := library.NewImportSessions(p.library).PendingSources(ctx)
	if err != nil {
		return nil, err
	}
	active, err := library.NewAcquisitions(p.library).ListActive(ctx)
	if err != nil {
		return nil, err
	}
	for _, each := range active {
		if each.DownloadDir != "" {
			pending = append(pending, each.DownloadDir)
		}
	}
	return pending, nil
}

func (p *process) orphanReferences(ctx context.Context) (orphans.References, error) {
	references := orphans.References{Hashes: map[string]string{}}
	pending, err := p.orphanPending(ctx)
	if err != nil {
		return references, err
	}
	references.Pending = pending
	acquisitions := library.NewAcquisitions(p.library)
	active, err := acquisitions.ListActive(ctx)
	if err != nil {
		return references, err
	}
	imported, err := acquisitions.ListImported(ctx)
	if err != nil {
		return references, err
	}
	for _, each := range append(active, imported...) {
		if each.DownloadDir != "" {
			references.Hashes[each.DownloadDir] = each.DownloadClientRef
		}
	}
	return references, nil
}

func (p *process) recycleUnclaimed(ctx context.Context, root, file string) error {
	recycling := settingsview.RecyclingFor(settingsview.Categories{Cache: p.cache}, nil)
	_, err := p.recycleBin().Put(ctx, library.PutRequest{
		RootPath: root, OriginalPath: file, Reason: library.ReasonUnclaimed, Retain: recycling.Retain,
	})
	return err
}
