package subtitles

import (
	"context"
	"errors"
	"log/slog"
	"sync"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/metadata/subtitleprovider"
)

// JobType fetches the subtitles the libraries' profiles want and the files lack.
const JobType = jobs.Type("subtitles.fetch_missing")

// TaskKey is the schedule entry the job runs under.
const TaskKey = "fetch_missing_subtitles"

// Definition runs in the background and writes files beside videos.
var Definition = jobs.Definition{
	Name: "Fetching subtitles", Type: JobType, Pool: jobs.PoolMetadata, Mutating: true, MaxAttempts: 2, Task: TaskKey,
}

const (
	// searchesPerRun bounds the provider calls of one run: a daily quota is small and a run is not the place to spend it all.
	searchesPerRun = 60
	// downloadsPerRun is below the smallest free daily download quota of the providers.
	downloadsPerRun = 15
	pagePerRead     = 20
	// failuresInARow ends a run whose providers keep failing.
	failuresInARow = 8
)

// Job fetches the best subtitle for each wanted one, library by library, resuming where the last run stopped.
type Job struct {
	Profiles Profiles
	Lister   Lister
	Fetcher  *Fetcher
	Logger   *slog.Logger

	mu     sync.Mutex
	resume map[int64]int64
}

func (j *Job) resumeAt(categoryID int64) int64 {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.resume[categoryID]
}

func (j *Job) remember(categoryID, afterID int64) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.resume == nil {
		j.resume = map[int64]int64{}
	}
	j.resume[categoryID] = afterID
}

// Run implements jobs.Handler.
func (j *Job) Run(ctx context.Context, _ jobs.Job) error {
	profiles, err := j.Profiles.SubtitleProfiles(ctx)
	if err != nil {
		return err
	}
	run := &runState{}
	for _, profile := range profiles {
		if !profile.Enabled || len(profile.Languages) == 0 {
			continue
		}
		if err := j.library(ctx, profile, run); err != nil {
			return err
		}
		if run.finished() {
			break
		}
	}
	j.Logger.InfoContext(ctx, "subtitles fetched", slog.Int("searches", run.searches), slog.Int("downloads", run.downloads), slog.Int("failures", run.failures))
	return nil
}

type runState struct {
	searches, downloads, failures, inARow int
	quotaSpent                            bool
}

func (r *runState) finished() bool {
	return r.searches >= searchesPerRun || r.downloads >= downloadsPerRun || r.inARow >= failuresInARow || r.quotaSpent
}

func (j *Job) library(ctx context.Context, profile settings.SubtitleProfile, run *runState) error {
	after := j.resumeAt(profile.CategoryID)
	for !run.finished() {
		found, next, err := j.Lister.Missing(ctx, profile.CategoryID, after, pagePerRead)
		if err != nil {
			return err
		}
		for _, wanted := range found {
			if err := j.file(ctx, profile, wanted, run); err != nil {
				return err
			}
			after = wanted.File.MediaObjectID
			if run.finished() {
				j.remember(profile.CategoryID, after)
				return nil
			}
		}
		if next == 0 {
			j.remember(profile.CategoryID, 0)
			return nil
		}
		after = next
	}
	j.remember(profile.CategoryID, after)
	return nil
}

func (j *Job) file(ctx context.Context, profile settings.SubtitleProfile, wanted WantedFile, run *runState) error {
	tracks := wanted.File.Tracks
	for _, want := range wanted.Missing {
		if err := ctx.Err(); err != nil {
			return err
		}
		if run.finished() {
			return nil
		}
		run.searches++
		candidates, failed, err := j.Fetcher.Search(ctx, wanted.File, want.Language, want.Forced, profile.HearingImpaired)
		if err != nil {
			return err
		}
		if len(failed) > 0 && len(candidates) == 0 {
			run.failures++
			run.inARow++
			continue
		}
		best, ok := Best(candidates, profile.MinScore)
		if !ok {
			continue
		}
		track, err := j.Fetcher.Fetch(ctx, wanted.File, best, tracks)
		switch {
		case errors.Is(err, subtitleprovider.ErrUnauthorized):
			run.quotaSpent = true
			j.Logger.WarnContext(ctx, "subtitle provider refused the download; stopping this run", slog.String("provider", best.Provider))
			return nil
		case errors.Is(err, ErrExists):
			// Something of that name is already there; the next probe records it.
			continue
		case err != nil:
			run.failures++
			run.inARow++
			j.Logger.WarnContext(ctx, "subtitle download failed", slog.Int64("media_object_id", wanted.File.MediaObjectID), slog.Any("error", err))
			continue
		}
		run.downloads++
		run.inARow = 0
		tracks = append(tracks, track)
	}
	return nil
}

// Enqueue submits one run; a second while one waits is the same work.
func Enqueue(ctx context.Context, queue *jobs.Queue) (jobs.EnqueueResult, error) {
	return queue.Enqueue(ctx, jobs.Request{Type: JobType, ActionKey: string(JobType), Priority: jobs.PriorityLow})
}
