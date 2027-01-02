// Package duplicates finds works the sources list under two ids, folds the clear ones and suggests the rest
// (documentation/reference/duplicate-works.md).
package duplicates

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/samework"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media"
)

// JobType is the pass that compares works sharing a name.
const JobType = jobs.Type("works.duplicates")

// ActionKey deduplicates the pass (Invariant 16).
const ActionKey = "works.duplicates"

// One run writes names for indexPerRun works, or compares judgePerRun and folds at most mergesPerRun of them.
const (
	indexPerRun  = 500
	judgePerRun  = 200
	mergesPerRun = 100
)

// Definition declares the pass: background metadata work, retried on transient failure.
var Definition = jobs.Definition{
	Name: "Finding works listed twice", Type: JobType, Pool: jobs.PoolMetadata, Mutating: true, MaxAttempts: 3,
}

// Works is the store the pass reads and records in.
type Works interface {
	WorksToIndex(ctx context.Context, mediaTypes []string, limit int) ([]int64, error)
	IndexWorks(ctx context.Context, ids []int64) error
	WorksToJudge(ctx context.Context, limit int) ([]int64, error)
	DuplicateWorks(ctx context.Context, ids []int64) ([]library.DuplicateWork, error)
	SameTitled(ctx context.Context, workID int64, mediaType string) (others []int64, group int, err error)
	MergeRefused(ctx context.Context, first, second int64) (bool, error)
	SetJudged(ctx context.Context, workID int64, suggested []library.DoubledWork) error
}

// Folder merges one work into another so that it can be undone.
type Folder interface {
	Fold(ctx context.Context, dropID, keepID int64, reason string) error
}

// Service is the pass's handler.
type Service struct {
	Works  Works
	Folder Folder
	Media  *media.Registry
	Logger *slog.Logger
	// Again queues the next run behind this one; nil leaves the rest to the schedule.
	Again func(context.Context) error
}

// policies answers the policy of every media type that compares its works.
func (s Service) policies() (map[string]samework.Policy, []string) {
	policies := map[string]samework.Policy{}
	var types []string
	for _, descriptor := range s.Media.Descriptors() {
		if module, ok := media.Capability[media.Deduplicating](s.Media, descriptor.Key); ok {
			policies[string(descriptor.Key)] = module.DuplicatePolicy()
			types = append(types, string(descriptor.Key))
		}
	}
	return policies, types
}

// Run writes the names of every work before any is compared, so a title's whole company is known when it is judged.
func (s Service) Run(ctx context.Context, _ jobs.Job) error {
	policies, types := s.policies()
	ids, err := s.Works.WorksToIndex(ctx, types, indexPerRun)
	if err != nil {
		return err
	}
	if len(ids) > 0 {
		if err := s.Works.IndexWorks(ctx, ids); err != nil {
			return err
		}
		return s.again(ctx)
	}
	ids, err = s.Works.WorksToJudge(ctx, judgePerRun)
	if err != nil {
		return err
	}
	folded := 0
	for _, id := range ids {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if folded == mergesPerRun {
			break
		}
		merged, err := s.judge(ctx, id, policies)
		if err != nil {
			return fmt.Errorf("duplicates: work %d: %w", id, err)
		}
		if merged {
			folded++
		}
	}
	if folded > 0 {
		s.logger().InfoContext(ctx, "works listed twice folded into one", slog.Int("folded", folded))
	}
	// A kept work is compared again, so a run that folded anything has more to do.
	if len(ids) == judgePerRun || folded > 0 {
		return s.again(ctx)
	}
	return nil
}

func (s Service) again(ctx context.Context) error {
	if s.Again == nil {
		return nil
	}
	return s.Again(ctx)
}

func (s Service) logger() *slog.Logger {
	if s.Logger == nil {
		return slog.Default()
	}
	return s.Logger
}

// judge compares one work with those sharing a name: it folds the first clear pair, else records the doubtful ones.
func (s Service) judge(ctx context.Context, id int64, policies map[string]samework.Policy) (bool, error) {
	works, err := s.Works.DuplicateWorks(ctx, []int64{id})
	if err != nil || len(works) == 0 {
		return false, err
	}
	self := works[0]
	others, group, err := s.Works.SameTitled(ctx, id, self.MediaType)
	if err != nil {
		return false, err
	}
	var candidates []library.DuplicateWork
	if len(others) > 0 {
		if candidates, err = s.Works.DuplicateWorks(ctx, others); err != nil {
			return false, err
		}
	}
	var suggested []library.DoubledWork
	for _, other := range candidates {
		policy := policies[self.MediaType]
		verdict := samework.Judge(policy, self.Facts, other.Facts, group)
		if verdict.Level >= samework.Version && samework.Unstated(policy, self.Facts, other.Facts) {
			if self, other, verdict, err = s.judgeRead(ctx, policy, self, other, group, verdict); err != nil {
				return false, err
			}
		}
		if verdict.Level == samework.Other {
			continue
		}
		refused, err := s.Works.MergeRefused(ctx, id, other.ID)
		if err != nil {
			return false, err
		}
		if refused {
			continue
		}
		drop, keep := Order(self, other)
		if verdict.Level == samework.Same {
			if err := s.Folder.Fold(ctx, drop.ID, keep.ID, "same work: "+reasonList(verdict.Reasons)); err != nil {
				// One pair that cannot be folded must not stop every later one: it is left for a person.
				s.logger().WarnContext(ctx, "works not folded", slog.Int64("work_id", drop.ID), slog.Int64("into_work_id", keep.ID), slog.Any("error", err))
			} else {
				return true, nil
			}
		}
		suggested = append(suggested, library.DoubledWork{
			WorkID: drop.ID, IntoWorkID: keep.ID, Version: verdict.Level == samework.Version, Reasons: verdict.Reasons,
		})
	}
	return false, s.Works.SetJudged(ctx, id, suggested)
}

// judgeRead reads both records from their source and judges them again. A source that could not be asked leaves the
// pair to a person until the weekly comparison asks again.
func (s Service) judgeRead(
	ctx context.Context, policy samework.Policy, self, other library.DuplicateWork, group int, verdict samework.Verdict,
) (library.DuplicateWork, library.DuplicateWork, samework.Verdict, error) {
	module, ok := media.Capability[media.Detailing](s.Media, media.Key(self.MediaType))
	if !ok {
		return self, other, verdict, nil
	}
	for _, id := range []int64{self.ID, other.ID} {
		if err := module.ReadDetails(ctx, id); err != nil {
			if ctx.Err() != nil {
				return self, other, verdict, ctx.Err()
			}
			s.logger().WarnContext(ctx, "work details not read", slog.Int64("work_id", id), slog.Any("error", err))
			return self, other, samework.Verdict{Level: samework.Weak, Reasons: append(verdict.Reasons, samework.OtherYear)}, nil
		}
	}
	works, err := s.Works.DuplicateWorks(ctx, []int64{self.ID, other.ID})
	if err != nil {
		return self, other, verdict, err
	}
	// One that is gone meanwhile has nothing to be judged with.
	if len(works) != 2 {
		return self, other, samework.Verdict{}, nil
	}
	if works[0].ID != self.ID {
		works[0], works[1] = works[1], works[0]
	}
	return works[0], works[1], samework.Judge(policy, works[0].Facts, works[1].Facts, group), nil
}

// Order says which of two works is folded into which: the one with files is kept, then the monitored one, then the
// one more is known of, then the older.
func Order(a, b library.DuplicateWork) (drop, keep library.DuplicateWork) {
	aBetter := a.ID < b.ID
	switch {
	case (a.Files > 0) != (b.Files > 0):
		aBetter = a.Files > 0
	case a.Monitored != b.Monitored:
		aBetter = a.Monitored
	case a.Richness != b.Richness:
		aBetter = a.Richness > b.Richness
	}
	if aBetter {
		return b, a
	}
	return a, b
}

func reasonList(reasons []samework.Reason) string {
	names := make([]string, len(reasons))
	for index, reason := range reasons {
		names[index] = strings.ReplaceAll(string(reason), "_", " ")
	}
	return strings.Join(names, ", ")
}

// Enqueue submits a pass; one asked for while a pass runs follows it.
func Enqueue(ctx context.Context, queue *jobs.Queue) (jobs.EnqueueResult, error) {
	return queue.Enqueue(ctx, jobs.Request{Type: JobType, ActionKey: ActionKey, Priority: jobs.PriorityLow, Repeat: true})
}
