package app

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"path"
	"time"

	"github.com/makearr/Solarr/cmd/solarr/adapters/settingsview"
	"github.com/makearr/Solarr/internal/acquiring/cutoff"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/statistics"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/moving/sidecar"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/scanning/probe"
)

// registerCutoffJob wires the cutoff check: one job in which every media type checks its own items.
func (p *process) registerCutoffJob(registry *jobs.Registry, executor *jobs.Executor) error {
	if err := registry.Register(cutoff.Definition); err != nil {
		return err
	}
	check := cutoff.NewJob(cutoff.Config{
		Desired: library.NewDesired(p.library), Settings: p.cache, Sources: p.cutoffSources, Logger: p.logger, Tally: p.recordCutoffTally,
	})
	executor.Handle(cutoff.JobType, p.unlessSafe(check))
	return nil
}

// cutoffSources lists the media types whose items are checked: the one a library holds, or every type for zero.
func (p *process) cutoffSources(categoryID int64) []cutoff.Source {
	var only media.Key
	if categoryID != 0 {
		category, found := p.cache.Snapshot().Category(categoryID)
		if !found {
			return nil
		}
		only = media.Key(category.MediaType)
	}
	var sources []cutoff.Source
	for _, descriptor := range p.media.Descriptors() {
		if only != "" && descriptor.Key != only {
			continue
		}
		if check, ok := media.Capability[media.Upgrading](p.media, descriptor.Key); ok {
			sources = append(sources, cutoff.Source{Name: string(descriptor.Key), Check: check})
		}
	}
	return sources
}

// recycleSuperseded moves a file an upgrade replaced, or a download that measured no better, to the
// recycle bin under its library's retention; keeperID is the file that replaced it, remembered so a revert can bring it back.
func (p *process) recycleSuperseded(ctx context.Context, mediaObjectID, categoryID, keeperID int64, replaced bool) error {
	reason := library.ReasonRejectedWorse
	if replaced {
		reason = library.ReasonReplaced
	}
	recycling := settingsview.RecyclingFor(settingsview.Categories{Cache: p.cache}, []int64{categoryID})
	if !replaced && p.cache.Snapshot().ImportDuplicateBlocklist() {
		p.blocklistRelease(ctx, mediaObjectID)
	}
	return p.fileRemover().RecycleFor(ctx, mediaObjectID, recycling, reason, keeperID)
}

// recycleRewritten moves the old bytes of a file Solarr is about to rewrite in place into its root's recycle bin, without
// telling the media servers or webhooks: the file stays in the library under the same name.
func (p *process) recycleRewritten(ctx context.Context, categoryID int64, root settings.RootFolder, target string) (string, error) {
	recycling := settingsview.RecyclingFor(settingsview.Categories{Cache: p.cache}, []int64{categoryID})
	rootID := root.ID
	entry, err := library.NewRecycleBin(p.library, p.fsys, clock.NewSystem()).WithOnline(p.rootOnline).Put(ctx, library.PutRequest{
		RootPath: root.Path, OriginalPath: target, RootFolderID: &rootID, Reason: library.ReasonReplaced, Retain: recycling.Retain,
	})
	return entry.RecycledPath, err
}

// blocklistRelease keeps out the release a file came in with, for a download that measured no better than what the
// library held; a file nobody downloaded has none.
func (p *process) blocklistRelease(ctx context.Context, mediaObjectID int64) {
	acquisition, found, err := library.NewAcquisitions(p.library).OfMediaObject(ctx, mediaObjectID)
	if err != nil || !found || (acquisition.CandidateGUID == "" && acquisition.ContentHash == "") {
		if err != nil {
			p.logger.Warn("duplicate blocklist: release not found", slog.Int64("media_object_id", mediaObjectID), slog.Any("error", err))
		}
		return
	}
	now := clock.NewSystem().Now()
	expires := now.Add(30 * 24 * time.Hour).Unix()
	if _, err := library.NewBlocklistStore(p.library).Create(ctx, library.NewBlocklistEntry{
		IndexerID: acquisition.IndexerID, GUID: acquisition.CandidateGUID, ContentHash: acquisition.ContentHash,
		Title: acquisition.CandidateTitle, DesiredItemID: acquisition.DesiredItemID, Reason: library.BlocklistRejectedWorse,
		Source: library.BlocklistSourceAuto, ExpiresAt: &expires, CreatedAt: now.Unix(),
	}); err != nil {
		p.logger.Warn("duplicate blocklist: not stored", slog.Int64("acquisition_id", acquisition.ID), slog.Any("error", err))
	}
}

// afterDownloadImported measures a download's files now and then settles its album: an upgrade
// replaces the files it beats instead of waiting for the nightly check.
func (p *process) afterDownloadImported(ctx context.Context, acquisition library.Acquisition) {
	if acquisition.DesiredItemID == nil {
		return
	}
	item, err := library.NewDesired(p.library).Get(ctx, *acquisition.DesiredItemID)
	if err != nil {
		p.logger.Warn("after import: album not found", slog.Any("error", err))
		return
	}
	if _, err := probe.Enqueue(ctx, p.queue); err != nil {
		p.logger.Warn("after import: probe not queued", slog.Any("error", err))
	}
	if err := p.enqueueWorkCutoff(ctx, item.WorkID, item.CategoryID); err != nil {
		p.logger.Warn("after import: cutoff check not queued", slog.Any("error", err))
	}
}

// enqueueWorkCutoff queues the cutoff check of one work.
func (p *process) enqueueWorkCutoff(ctx context.Context, workID, categoryID int64) error {
	payload, err := json.Marshal(cutoff.Payload{WorkID: workID, CategoryID: categoryID})
	if err != nil {
		return err
	}
	_, err = p.queue.Enqueue(ctx, jobs.Request{
		Type: cutoff.JobType, ActionKey: fmt.Sprintf("%s:%d", cutoff.JobType, workID),
		Priority: jobs.PriorityLow, Payload: payload,
	})
	return err
}

// settleAfterImport measures what an import placed and queues the cutoff check, so a file that strictly beats an owned
// one replaces it now instead of at the nightly check; a tie or a loss keeps the owned file.
func (p *process) settleAfterImport(ctx context.Context) {
	if _, err := probe.Enqueue(ctx, p.queue); err != nil {
		p.logger.Warn("after import: probe not queued", slog.Any("error", err))
	}
	if _, err := p.enqueueCutoff(ctx); err != nil {
		p.logger.Warn("after import: cutoff check not queued", slog.Any("error", err))
	}
}

func (p *process) enqueueCutoff(ctx context.Context) (jobs.EnqueueResult, error) {
	return p.queue.Enqueue(ctx, jobs.Request{
		Type: cutoff.JobType, ActionKey: string(cutoff.JobType), Priority: jobs.PriorityLow, Payload: []byte("{}"),
	})
}

// recordCutoffTally stores how many files each library holds below its cutoff and its target, and the files furthest
// from the target, for the statistics page.
func (p *process) recordCutoffTally(ctx context.Context, source string, tallies map[int64]cutoff.Tally) error {
	now := clock.NewSystem().Now().Unix()
	rollup := statistics.NewRollup(p.statistics)
	works := library.NewWorks(p.library)
	figures := make([]statistics.Figure, 0, 2*len(tallies))
	for categoryID, tally := range tallies {
		dimension := statistics.Dimension(categoryID, source)
		figures = append(figures,
			statistics.Figure{Metric: library.StatFilesBelowCutoff, Dimension: dimension, Value: float64(tally.BelowCutoff), Count: tally.Judged},
			statistics.Figure{Metric: library.StatFilesBelowTarget, Dimension: dimension, Value: float64(tally.BelowTarget), Count: tally.Judged})
	}
	if err := rollup.Set(ctx, figures, now); err != nil {
		return err
	}
	for categoryID, tally := range tallies {
		worst := make([]statistics.Figure, 0, len(tally.Worst))
		for _, file := range tally.Worst {
			title, err := works.TitleOf(ctx, file.WorkID)
			if err != nil {
				continue
			}
			key := fmt.Sprintf("%s|%d|%s|%d|%s", source, file.WorkID, file.Ref, file.Percent, title)
			worst = append(worst, statistics.Figure{
				Metric: library.StatWorstFiles, Dimension: statistics.Dimension(categoryID, key), Value: float64(file.Percent),
			})
		}
		if err := rollup.ReplaceKeyed(ctx, library.StatWorstFiles, categoryID, source+"|", worst, now); err != nil {
			return err
		}
	}
	return nil
}

// handOverSidecars moves the subtitles beside a replaced episode file to the file replacing it.
func (p *process) handOverSidecars(ctx context.Context, fromMediaObjectID, toMediaObjectID int64) error {
	physical := library.NewPhysical(p.library)
	absolute := func(mediaObjectID int64) (string, bool) {
		paths, err := physical.PathsForObject(ctx, mediaObjectID)
		if err != nil || len(paths) == 0 {
			return "", false
		}
		root, found := settingsview.RootFolderPath(p.cache)(paths[0].RootFolderID)
		return path.Join(root, paths[0].RelPath), found
	}
	from, fromFound := absolute(fromMediaObjectID)
	to, toFound := absolute(toMediaObjectID)
	if !fromFound || !toFound {
		return nil
	}
	return sidecar.HandOverSidecars(ctx, p.fsys, from, to)
}
