package adapters

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/statistics"
	"github.com/makearr/Solarr/internal/service/transcoder"
)

// Transcode satisfies apiserver.TranscodePipeline over the conversion pipeline, its items and the savings statistics.
type Transcode struct {
	Library  library.TranscodeItems
	Service  *transcoder.Service
	Stats    statistics.Transcodes
	Settings *settings.Cache
}

var transcodeKinds = []string{"video", "audio", "comic", "ebook"}

func countsView(counts map[library.TranscodeState]int64) apiserver.TranscodeCountsView {
	return apiserver.TranscodeCountsView{
		Needed: counts[library.TranscodeNeeded], Running: counts[library.TranscodeRunning], Done: counts[library.TranscodeDone],
		NotNeeded: counts[library.TranscodeNotNeeded], Failed: counts[library.TranscodeFailed], Blocked: counts[library.TranscodeBlocked],
	}
}

func savingsView(total statistics.TranscodeTotal) apiserver.TranscodeSavingsView {
	return apiserver.TranscodeSavingsView{Files: total.Files, OriginalBytes: total.OriginalBytes, ResultBytes: total.ResultBytes, EncodeSeconds: total.EncodeSeconds}
}

func (a Transcode) Summary(ctx context.Context) (apiserver.TranscodeSummaryView, error) {
	libraries, err := a.Settings.TranscodeLibraries(ctx)
	if err != nil {
		return apiserver.TranscodeSummaryView{}, err
	}
	perKind, all, err := a.Stats.Totals(ctx)
	if err != nil {
		return apiserver.TranscodeSummaryView{}, err
	}
	overall, err := a.Library.Counts(ctx, 0)
	if err != nil {
		return apiserver.TranscodeSummaryView{}, err
	}
	out := apiserver.TranscodeSummaryView{Enabled: a.Settings.Snapshot().TranscodeGlobal().Enabled, Totals: savingsView(all), Counts: countsView(overall)}
	for _, one := range libraries {
		if !one.Supported() {
			continue
		}
		counts, err := a.Library.Counts(ctx, one.CategoryID)
		if err != nil {
			return apiserver.TranscodeSummaryView{}, err
		}
		view := apiserver.TranscodeLibraryView{CategoryID: one.CategoryID, TargetID: one.Target.ID, Name: one.Name, Kind: one.Kind(), Enabled: one.Enabled, Counts: countsView(counts)}
		for _, total := range perKind {
			if total.CategoryID == one.CategoryID {
				view.Savings.Files += total.Files
				view.Savings.OriginalBytes += total.OriginalBytes
				view.Savings.ResultBytes += total.ResultBytes
				view.Savings.EncodeSeconds += total.EncodeSeconds
			}
		}
		if stored, err := a.Settings.TranscodeSetup(ctx, one.Target.ID); err == nil {
			view.Warnings = settings.TranscodeWarningsOf(one.Kind(), stored.Setup, *one.Target)
		}
		if ratios, err := a.Library.DoneRatios(ctx, one.CategoryID); err == nil {
			if warning, ok := settings.TranscodeResultsWarning(ratios, *one.Target); ok {
				view.Warnings = append(view.Warnings, warning)
			}
		}
		out.Libraries = append(out.Libraries, view)
	}
	for _, kind := range transcodeKinds {
		health, err := a.Library.Health(ctx, kind)
		if err != nil {
			return apiserver.TranscodeSummaryView{}, err
		}
		view := apiserver.TranscodeHealthView{Kind: kind, Mode: health.Mode, LastError: health.LastError, ConsecutiveFailures: health.ConsecutiveFailures}
		if health.BackoffUntil != 0 {
			view.BackoffUntil = time.Unix(health.BackoffUntil, 0)
		}
		out.Health = append(out.Health, view)
	}
	if out.OriginalsBytes, err = a.Library.OriginalsKept(ctx); err != nil {
		return apiserver.TranscodeSummaryView{}, err
	}
	var nextExpiry int64
	if out.OriginalsCount, nextExpiry, err = a.Library.OriginalsHeld(ctx); err != nil {
		return apiserver.TranscodeSummaryView{}, err
	}
	if nextExpiry != 0 {
		out.OriginalsNextExpiry = time.Unix(nextExpiry, 0)
	}
	out.DiskFullRoots = a.Service.BlockedRoots()
	out.HeldReason = a.Service.Held()
	return out, nil
}

func itemView(item library.TranscodeItem, relPath string) apiserver.TranscodeItemView {
	return apiserver.TranscodeItemView{
		MediaObjectID: item.MediaObjectID, CategoryID: item.CategoryID, Path: relPath, Kind: item.Kind, State: string(item.State), Lane: item.Lane,
		ReasonsJSON: item.ReasonsJSON, WarningsJSON: item.WarningsJSON, PlanJSON: item.PlanJSON, Attempts: item.Attempts, Pass: item.Pass,
		Interrupted: item.Interrupted, FailureCode: item.FailureCode, LastError: item.LastError, Engine: item.Engine,
		OriginalSizeBytes: item.OriginalSizeBytes, ResultSizeBytes: item.ResultSizeBytes, ResultRatioPct: item.ResultRatioPct, EncodeSeconds: item.EncodeSeconds,
		FinishedAt: item.FinishedAt, Restorable: item.State == library.TranscodeDone && item.OriginalRecycleID != 0,
	}
}

func (a Transcode) Items(ctx context.Context, query apiserver.TranscodeItemsQuery) ([]apiserver.TranscodeItemView, error) {
	listed, err := a.Library.List(ctx, library.TranscodeFilter{
		CategoryID: query.CategoryID, State: library.TranscodeState(query.State), Kind: query.Kind, Search: query.Search, AfterID: query.AfterID, PageSize: query.Size,
		Sort: query.Sort, Descending: query.Descending, Offset: query.Offset,
	})
	if err != nil {
		return nil, err
	}
	return a.viewsOf(ctx, listed)
}

// overviewSize is how many files each side of the overview lists.
const overviewSize = 20

// Overview answers the last converted files and the next ones the dispatcher will start, both narrowed by the filter.
func (a Transcode) Overview(ctx context.Context, categoryID int64, kind string) (recent, upcoming []apiserver.TranscodeItemView, err error) {
	done, err := a.Library.Recent(ctx, categoryID, kind, overviewSize)
	if err != nil {
		return nil, nil, err
	}
	if recent, err = a.viewsOf(ctx, done); err != nil {
		return nil, nil, err
	}
	picks, err := a.Service.UpNext(ctx, categoryID, kind, overviewSize)
	if err != nil {
		return nil, nil, err
	}
	ids := make([]int64, len(picks))
	waiting := make(map[int64]string, len(picks))
	for i, pick := range picks {
		ids[i] = pick.Candidate.MediaObjectID
		waiting[ids[i]] = pick.Waiting
	}
	next, err := a.Library.ListedByIDs(ctx, ids)
	if err != nil {
		return nil, nil, err
	}
	upcoming, err = a.viewsOf(ctx, next)
	for i := range upcoming {
		upcoming[i].Waiting = waiting[upcoming[i].MediaObjectID]
	}
	return recent, upcoming, err
}

// viewsOf turns listed items into views, with the originals still restorable and the converted copies marked.
func (a Transcode) viewsOf(ctx context.Context, listed []library.TranscodeListed) ([]apiserver.TranscodeItemView, error) {
	views := make([]apiserver.TranscodeItemView, len(listed))
	var recycleIDs []int64
	for i, one := range listed {
		views[i] = itemView(one.Item, one.RelPath)
		views[i].WorkID = one.WorkID
		if views[i].OriginalSizeBytes == 0 {
			views[i].OriginalSizeBytes = one.SizeBytes
		}
		if views[i].Restorable {
			recycleIDs = append(recycleIDs, one.Item.OriginalRecycleID)
		}
	}
	for i, one := range listed {
		a.offerCopy(ctx, &views[i], one.Item)
		if views[i].Waiting == "" {
			views[i].Waiting = a.Service.ConversionBlockOn(one.Item.CategoryID, one.RootFolderID)
		}
	}
	expiries, err := a.Library.OriginalExpiries(ctx, recycleIDs)
	if err != nil {
		return nil, err
	}
	for i, one := range listed {
		a.markRestorable(&views[i], one.Item.OriginalRecycleID, expiries)
	}
	return views, nil
}

func (a Transcode) Item(ctx context.Context, id int64) (apiserver.TranscodeItemView, bool, error) {
	item, found, err := a.Library.Get(ctx, id)
	if err != nil {
		return apiserver.TranscodeItemView{}, false, err
	}
	if !found {
		return a.unjudged(ctx, id)
	}
	paths, err := a.Library.Paths(ctx, id)
	if err != nil {
		return apiserver.TranscodeItemView{}, false, err
	}
	relPath := ""
	if len(paths) > 0 {
		relPath = paths[0].RelPath
	}
	view := itemView(item, relPath)
	if fresh, ok, err := a.Service.FreshPlan(ctx, id); err != nil {
		return apiserver.TranscodeItemView{}, false, err
	} else if ok {
		view.ReasonsJSON, view.PlanJSON, view.WarningsJSON = fresh.ReasonsJSON, fresh.PlanJSON, fresh.WarningsJSON
	}
	if block, err := a.Service.ConversionBlock(ctx, id); err != nil {
		return apiserver.TranscodeItemView{}, false, err
	} else if block != "" && view.Waiting == "" {
		view.Waiting = block
	}
	a.offerCopy(ctx, &view, item)
	if view.Restorable {
		expiries, err := a.Library.OriginalExpiries(ctx, []int64{item.OriginalRecycleID})
		if err != nil {
			return apiserver.TranscodeItemView{}, false, err
		}
		a.markRestorable(&view, item.OriginalRecycleID, expiries)
	}
	return view, true, nil
}

// unjudged answers a file nothing judged only when it cannot be converted at all, so the reason shows before anyone asks for a conversion.
func (a Transcode) unjudged(ctx context.Context, id int64) (apiserver.TranscodeItemView, bool, error) {
	categoryID, kind, block, found, err := a.Service.ConversionTarget(ctx, id)
	if err != nil || !found || block == "" {
		return apiserver.TranscodeItemView{}, false, err
	}
	paths, err := a.Library.Paths(ctx, id)
	if err != nil {
		return apiserver.TranscodeItemView{}, false, err
	}
	relPath := ""
	if len(paths) > 0 {
		relPath = paths[0].RelPath
	}
	return apiserver.TranscodeItemView{
		MediaObjectID: id, CategoryID: categoryID, Path: relPath, Kind: kind, State: string(library.TranscodeNotNeeded), Waiting: block,
	}, true, nil
}

// offerCopy lets an item converted off a read-only root be put back: its copy goes to the bin and the original stays.
func (a Transcode) offerCopy(ctx context.Context, view *apiserver.TranscodeItemView, item library.TranscodeItem) {
	if item.State != library.TranscodeDone || item.OriginalRecycleID != 0 {
		return
	}
	if _, rel, found, err := a.Library.ConvertedCopyPath(ctx, item.MediaObjectID); err == nil && found {
		view.Restorable, view.CopyPath = true, rel
	}
}

// markRestorable dates the restore window, or withdraws it when the bin no longer holds the original.
func (Transcode) markRestorable(view *apiserver.TranscodeItemView, recycleID int64, expiries map[int64]int64) {
	// A converted copy keeps its read-only original in place: it has no bin entry to date or lose.
	if !view.Restorable || recycleID == 0 {
		return
	}
	expiry, kept := expiries[recycleID]
	view.Restorable = kept
	if kept {
		view.RestorableUntil = time.Unix(expiry, 0)
	}
}

func (a Transcode) Retry(ctx context.Context, query apiserver.TranscodeRetryQuery) (int64, error) {
	count, err := a.Service.Retry(ctx, transcoder.Selection{
		IDs: query.IDs, State: library.TranscodeState(query.State), CategoryID: query.CategoryID, Kind: query.Kind, Search: query.Search, Excluded: query.Excluded,
	}, transcoder.Override{Quality: query.Quality, VideoBitrateKbps: query.VideoBitrateKbps, Preset: query.Preset, Engine: query.Engine}, !query.Preview)
	if errors.Is(err, transcoder.ErrBadOverride) {
		return 0, apiserver.ErrTranscodeBadRetry
	}
	return count, err
}

func (a Transcode) Restore(ctx context.Context, id int64) error {
	err := a.Service.Restore(ctx, id)
	switch {
	case errors.Is(err, library.ErrNoTranscodeItem):
		return apiserver.ErrTranscodeNoItem
	case errors.Is(err, transcoder.ErrOriginalGone):
		return apiserver.ErrTranscodeOriginalGone
	case errors.Is(err, transcoder.ErrNotRestorable):
		return apiserver.ErrTranscodeNotRestorable
	case errors.Is(err, transcoder.ErrOriginalBlocked):
		return apiserver.ErrTranscodePlaceTaken
	case errors.Is(err, transcoder.ErrRootUnavailable):
		return apiserver.ErrTranscodeFolder
	}
	return err
}

func (a Transcode) Run(ctx context.Context, id int64) error {
	err := a.Service.RunNow(ctx, id)
	switch {
	case errors.Is(err, transcoder.ErrRunNoTarget):
		return fmt.Errorf("%w: %s", apiserver.ErrTranscodeNoTarget, strings.TrimPrefix(err.Error(), transcoder.ErrRunNoTarget.Error()+": "))
	case errors.Is(err, transcoder.ErrRunAlreadyRunning):
		return apiserver.ErrTranscodeRunning
	case errors.Is(err, transcoder.ErrRunReadOnly):
		return apiserver.ErrTranscodeReadOnly
	case errors.Is(err, transcoder.ErrRunSafeMode):
		return apiserver.ErrTranscodeSafeMode
	case errors.Is(err, transcoder.ErrRunHeld):
		return fmt.Errorf("%w: %s", apiserver.ErrTranscodeHeld, strings.TrimPrefix(err.Error(), transcoder.ErrRunHeld.Error()+": "))
	case errors.Is(err, transcoder.ErrRunMissing):
		return apiserver.ErrTranscodeMissing
	case errors.Is(err, transcoder.ErrRunLinkedCopies):
		return apiserver.ErrTranscodeLinkedCopies
	}
	return err
}

func (a Transcode) ResumeHealth(ctx context.Context, kind string) error {
	return a.Service.ResumeHealth(ctx, kind)
}
