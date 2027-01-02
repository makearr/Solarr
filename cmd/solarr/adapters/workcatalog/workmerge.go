package workcatalog

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/statistics"
	"github.com/makearr/Solarr/internal/media"
)

// WorkMerger implements apiserver.WorkMerger: library.db in one transaction, then the history in statistics.db and
// the media type's own placing of the files (no join across the two databases, section 4.3).
type WorkMerger struct {
	Identity library.Identity
	History  statistics.History
	Registry *media.Registry
	Logger   *slog.Logger
}

// Suggestion implements apiserver.WorkMerger.
func (m WorkMerger) Suggestion(ctx context.Context, id int64) (gen.WorkMergeSuggestion, bool, error) {
	suggestion, found, err := m.Identity.MergeSuggestionFor(ctx, id)
	if err != nil || !found {
		return gen.WorkMergeSuggestion{}, false, err
	}
	answer := gen.WorkMergeSuggestion{IntoWorkId: suggestion.IntoWorkID, Title: suggestion.Title}
	if suggestion.LeadName != "" {
		answer.LeadName = &suggestion.LeadName
	}
	return answer, true, nil
}

// Merge implements apiserver.WorkMerger. What follows the library's own transaction is best effort: the merge has
// happened, so a failure there is logged, never undone.
func (m WorkMerger) Merge(ctx context.Context, dropID, keepID int64, preview bool) (gen.WorkMerge, error) {
	var merged library.WorkMerge
	var err error
	if preview {
		merged, err = m.Identity.PreviewWorkMerge(ctx, dropID, keepID)
	} else {
		merged, _, err = m.Identity.MergeWorkRevertibly(ctx, dropID, keepID, "merged by hand")
	}
	if errors.Is(err, library.ErrMergeRefused) {
		return gen.WorkMerge{}, fmt.Errorf("%w: %w", apiserver.ErrMergeRefused, err)
	}
	if err != nil {
		return gen.WorkMerge{}, err
	}
	if !preview {
		m.follow(ctx, dropID, keepID)
	}
	return gen.WorkMerge{
		DropId: merged.DropID, KeepId: merged.KeepID, DropTitle: merged.DropTitle, KeepTitle: merged.KeepTitle,
		Files: merged.Files, WantedItems: merged.WantedItems, Acquisitions: merged.Acquisitions, ImportUnits: merged.ImportUnits,
	}, nil
}

// Fold merges as Merge does, keeping what an undo needs under the reason given.
func (m WorkMerger) Fold(ctx context.Context, dropID, keepID int64, reason string) error {
	if _, _, err := m.Identity.MergeWorkRevertibly(ctx, dropID, keepID, reason); err != nil {
		return err
	}
	m.follow(ctx, dropID, keepID)
	return nil
}

// follow carries a merge into what the library's own transaction does not reach.
func (m WorkMerger) follow(ctx context.Context, dropID, keepID int64) {
	if err := m.History.MoveWork(ctx, dropID, keepID); err != nil {
		m.Logger.Warn("merged work's history not moved", slog.Int64("work_id", dropID), slog.Any("error", err))
	}
	m.Realign(ctx, keepID)
}

// Realign places a work's claimed files on its own parts, as after a merge; for a work whose type does nothing of the kind it is a no-op.
func (m WorkMerger) Realign(ctx context.Context, keepID int64) {
	mediaType, err := m.Identity.WorkMediaType(ctx, keepID)
	if err != nil {
		m.Logger.Warn("merged work's files not placed", slog.Int64("work_id", keepID), slog.Any("error", err))
		return
	}
	module, ok := media.Capability[media.Merging](m.Registry, media.Key(mediaType))
	if !ok {
		return
	}
	if err := module.AfterMerge(ctx, keepID); err != nil {
		m.Logger.Warn("merged work's files not placed", slog.Int64("work_id", keepID), slog.Any("error", err))
	}
}

// Absorbed implements apiserver.WorkMerger.
func (m WorkMerger) Absorbed(ctx context.Context, keepID int64) ([]gen.WorkMergeEntry, error) {
	merges, err := m.Identity.MergesInto(ctx, keepID)
	if err != nil {
		return nil, err
	}
	out := make([]gen.WorkMergeEntry, len(merges))
	for at, merge := range merges {
		out[at] = gen.WorkMergeEntry{Id: merge.ID, WorkId: merge.DroppedWorkID, Title: merge.Title, Reason: merge.Reason, MergedAt: merge.MergedAt}
	}
	return out, nil
}

// Undo implements apiserver.WorkMerger: only a merge into this work, so one work's page cannot undo another's.
func (m WorkMerger) Undo(ctx context.Context, keepID, mergeID int64) error {
	merges, err := m.Identity.MergesInto(ctx, keepID)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(merges, func(merge library.AbsorbedMerge) bool { return merge.ID == mergeID }) {
		return fmt.Errorf("%w: no such merge into this work", apiserver.ErrMergeRefused)
	}
	if _, err := m.Identity.UnmergeWork(ctx, mergeID); err != nil {
		if errors.Is(err, library.ErrUnmergeRefused) {
			return fmt.Errorf("%w: %w", apiserver.ErrMergeRefused, err)
		}
		return err
	}
	return nil
}

// Duplicates implements apiserver.WorkMerger.
func (m WorkMerger) Duplicates(ctx context.Context, filter apiserver.PairFilter, after string, limit int) (gen.DuplicateWorkPage, error) {
	var cursor library.SuggestionCursor
	if after != "" {
		if _, err := fmt.Sscanf(after, "%d:%d", &cursor.Score, &cursor.WorkID); err != nil {
			return gen.DuplicateWorkPage{}, apiserver.ErrBadCursor
		}
	}
	listed, total, err := m.Identity.MergeSuggestions(ctx, library.SuggestionFilter(filter), cursor, limit)
	if err != nil {
		return gen.DuplicateWorkPage{}, err
	}
	page := gen.DuplicateWorkPage{Items: make([]gen.DuplicateWorkPair, len(listed)), Total: total}
	for at, pair := range listed {
		reasons := make([]string, len(pair.Reasons))
		for index, reason := range pair.Reasons {
			reasons[index] = string(reason)
		}
		page.Items[at] = gen.DuplicateWorkPair{
			WorkId: pair.WorkID, IntoWorkId: pair.IntoWorkID, Title: pair.Title, IntoTitle: pair.IntoTitle, Year: pair.Year,
			IntoYear: pair.IntoYear, LeadName: pair.LeadName, IntoLeadName: pair.IntoLeadName, Files: pair.Files,
			IntoFiles: pair.IntoFiles, Version: pair.Version, Reasons: reasons,
		}
	}
	if len(listed) == limit {
		next := fmt.Sprintf("%d:%d", listed[limit-1].Score, listed[limit-1].WorkID)
		page.NextAfter = &next
	}
	return page, nil
}

// Settle implements apiserver.WorkMerger. A work merged earlier in the same request stands for the one that took it over.
func (m WorkMerger) Settle(ctx context.Context, pairs []apiserver.WorkPair, separate bool) (done, failed int64, err error) {
	gone := map[int64]int64{}
	now := func(id int64) int64 {
		for gone[id] != 0 {
			id = gone[id]
		}
		return id
	}
	for _, pair := range pairs {
		if separate {
			if err := m.Identity.RefuseMerge(ctx, pair.WorkID, pair.IntoWorkID); err != nil {
				return done, failed, err
			}
			done++
			continue
		}
		drop, keep := now(pair.WorkID), now(pair.IntoWorkID)
		if drop == keep {
			done++
			continue
		}
		if err := m.Fold(ctx, drop, keep, "confirmed as one work"); err != nil {
			if ctx.Err() != nil {
				return done, failed, ctx.Err()
			}
			m.Logger.Warn("suggested pair not merged", slog.Int64("work_id", drop), slog.Int64("into_work_id", keep), slog.Any("error", err))
			failed++
			continue
		}
		gone[drop] = keep
		done++
	}
	return done, failed, nil
}
