// Package franchisefacts fills in the picture and work count a provider holds for a collection, off the request that lists it.
package franchisefacts

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// JobType is the pass that asks the providers for what collections lack.
const JobType = jobs.Type("franchise.facts")

// ActionKey deduplicates the pass (Invariant 16).
const ActionKey = "franchise.facts"

// PerLibrary bounds the collections one pass asks about in a library; the rest follow on the next run.
const PerLibrary = 15

// RecheckAfter is how long a collection the provider could tell nothing about is left alone.
const RecheckAfter = 7 * 24 * time.Hour

// Definition declares the pass: background metadata work, retried on transient failure.
var Definition = jobs.Definition{
	Name: "Filling in collection pictures and counts", Type: JobType, Pool: jobs.PoolMetadata, Mutating: true, MaxAttempts: 3,
}

// Libraries lists the libraries (categories) in the order they are shown.
type Libraries interface {
	Categories() []settings.Category
}

// Franchises is the collections store: listing, and keeping what a provider said.
type Franchises interface {
	InCategory(ctx context.Context, mediaType string, categoryID int64) ([]library.FranchiseRow, error)
	SetTotal(ctx context.Context, id, total int64) error
	SetAbsent(ctx context.Context, id int64, held int, absent []library.AbsentWork) (int64, error)
	SetPoster(ctx context.Context, id int64, posterURL string) error
	SetAliases(ctx context.Context, id int64, name, source string, aliases []library.FranchiseAlias) error
	SetFactsChecked(ctx context.Context, id, checkedAt int64) error
}

// Service is the pass's handler.
type Service struct {
	Libraries  Libraries
	Franchises Franchises
	Media      *media.Registry
	Clock      clock.Clock
	Logger     *slog.Logger
	// Filled is told which library gained pictures or counts, so a page showing it can refresh; nil tells no one.
	Filled func(categoryID int64)
}

// Absent names the works a provider lists and the library lacks, as a collection's count keeps them.
func Absent(missing []media.FranchiseMember) []library.AbsentWork {
	out := make([]library.AbsentWork, len(missing))
	for index, member := range missing {
		out[index] = library.AbsentWork{Provider: member.Provider, ExternalID: member.ExternalID}
	}
	return out
}

// Run asks each library's media type for the facts and the lacked works of the collections not asked within RecheckAfter,
// the longest unasked first, and stamps every one asked, so none is asked on every pass.
func (s Service) Run(ctx context.Context, _ jobs.Job) error {
	logger := s.Logger
	if logger == nil {
		logger = slog.Default()
	}
	now := s.Clock.Now()
	filled := 0
	for _, category := range s.Libraries.Categories() {
		provider, ok := media.Capability[media.Franchising](s.Media, media.Key(category.MediaType))
		if !ok {
			continue
		}
		rows, err := s.Franchises.InCategory(ctx, category.MediaType, category.ID)
		if err != nil {
			logger.WarnContext(ctx, "collection facts could not list a library", slog.Int64("category_id", category.ID), slog.Any("error", err))
			continue
		}
		var asked []media.FranchiseRef
		byID := map[int64]library.FranchiseRow{}
		slices.SortStableFunc(rows, func(a, b library.FranchiseRow) int { return cmp.Compare(a.FactsCheckedAt, b.FactsCheckedAt) })
		for _, row := range rows {
			due := time.Unix(row.FactsCheckedAt, 0).Add(RecheckAfter).Before(now)
			if row.Kind == library.FranchiseKind && due && len(asked) < PerLibrary {
				asked = append(asked, media.FranchiseRef{ID: row.ID, ExternalID: row.ExternalID})
				byID[row.ID] = row
			}
		}
		if len(asked) == 0 {
			continue
		}
		facts := provider.FranchiseFacts(ctx, asked)
		filledBefore := filled
		for _, ref := range asked {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			fact, row := facts[ref.ID], byID[ref.ID]
			if fact.Failed {
				// Stamped so it falls due again after failureRetryAfter, not after the week a real answer earns.
				if err := s.Franchises.SetFactsChecked(ctx, ref.ID, now.Add(failureRetryAfter-RecheckAfter).Unix()); err != nil {
					logger.WarnContext(ctx, "collection facts retry not stamped", slog.Int64("franchise_id", ref.ID), slog.Any("error", err))
				}
				continue
			}
			stored := 0
			var err error
			if fact.Total > 0 && int64(fact.Total) != row.Total {
				err = s.Franchises.SetTotal(ctx, ref.ID, int64(fact.Total))
				stored++
			}
			if err == nil && fact.PosterURL != "" && row.PosterURL == "" {
				err = s.Franchises.SetPoster(ctx, ref.ID, fact.PosterURL)
				stored++
			}
			if err == nil {
				var changed bool
				changed, err = s.count(ctx, provider, category.ID, row)
				if changed {
					stored++
				}
			}
			if err == nil && len(fact.Names) > 0 {
				names := make([]library.FranchiseAlias, len(fact.Names))
				for index, name := range fact.Names {
					names[index] = library.FranchiseAlias{Name: name.Name, Language: name.Language}
				}
				err = s.Franchises.SetAliases(ctx, ref.ID, row.Name, fact.NameSource, names)
			}
			if err != nil {
				// Not stamped as asked, so the next pass asks again.
				logger.WarnContext(ctx, "collection facts not stored", slog.Int64("franchise_id", ref.ID), slog.Any("error", err))
				continue
			}
			filled += stored
			if err := s.Franchises.SetFactsChecked(ctx, ref.ID, now.Unix()); err != nil {
				logger.WarnContext(ctx, "collection facts check not stamped", slog.Int64("franchise_id", ref.ID), slog.Any("error", err))
			}
		}
		if filled > filledBefore && s.Filled != nil {
			s.Filled(category.ID)
		}
	}
	logger.Info("collection facts pass finished", slog.Int("filled", filled))
	return nil
}

// count stores how many works the collection has; a provider that cannot be asked leaves the count as it was.
func (s Service) count(ctx context.Context, provider media.Franchising, categoryID int64, row library.FranchiseRow) (bool, error) {
	missing, err := provider.MissingFranchiseMembers(ctx, categoryID, row.ID)
	if errors.Is(err, media.ErrNotWired) || errors.Is(err, media.ErrSourceUnavailable) || (err == nil && missing == nil) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	total, err := s.Franchises.SetAbsent(ctx, row.ID, len(row.Members), Absent(missing))
	return total != row.Total, err
}

// failureRetryAfter is how soon a franchise whose provider could not be asked is asked again.
const failureRetryAfter = time.Hour

// Enqueue submits the pass.
func Enqueue(ctx context.Context, queue *jobs.Queue) (jobs.EnqueueResult, error) {
	return queue.Enqueue(ctx, jobs.Request{Type: JobType, ActionKey: ActionKey, Priority: jobs.PriorityLow})
}
