package subtitles

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/subtitlefile"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/metadata/subtitleprovider"
	"github.com/makearr/Solarr/internal/platform/clock"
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
	// Counts, when set, keeps each library's per-language missing counters.
	Counts MissingCounters
	Clock  clock.Clock

	mu sync.Mutex
	// resume and upgradeResume are where the missing walk and the upgrade walk of each library stopped.
	resume, upgradeResume map[int64]int64
}

func (j *Job) resumeAt(from map[int64]int64, categoryID int64) int64 {
	j.mu.Lock()
	defer j.mu.Unlock()
	return from[categoryID]
}

func (j *Job) remember(into *map[int64]int64, categoryID, afterID int64) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if *into == nil {
		*into = map[int64]int64{}
	}
	(*into)[categoryID] = afterID
}

// Run implements jobs.Handler.
func (j *Job) Run(ctx context.Context, _ jobs.Job) error {
	profiles, err := j.Profiles.SubtitleProfiles(ctx)
	if err != nil {
		return err
	}
	providers, err := j.Fetcher.Providers.Enabled(ctx)
	if err != nil {
		return err
	}
	run := &runState{providers: len(providers), refused: map[string]bool{}}
	for _, profile := range profiles {
		if !profile.Enabled || len(profile.Languages) == 0 {
			continue
		}
		if err := j.library(ctx, profile, run, j.Lister.Missing, &j.resume, j.file); err != nil {
			return err
		}
		if run.finished() {
			break
		}
	}
	// Upgrades come after every missing subtitle, so a spent budget is never taken from a file that has none.
	for _, profile := range profiles {
		if run.finished() {
			break
		}
		if !profile.Enabled || len(profile.Languages) == 0 {
			continue
		}
		if err := j.library(ctx, profile, run, j.Lister.Upgradable, &j.upgradeResume, j.upgrade); err != nil {
			return err
		}
	}
	if err := j.Recount(ctx); err != nil {
		return err
	}
	j.Logger.InfoContext(ctx, "subtitles fetched", slog.Int("searches", run.searches), slog.Int("downloads", run.downloads), slog.Int("failures", run.failures))
	return nil
}

type runState struct {
	searches, downloads, failures, inARow int
	// providers is how many are switched on; refused are those that turned a download away (a spent quota, a bad login).
	providers int
	refused   map[string]bool
}

func (r *runState) finished() bool {
	return r.searches >= searchesPerRun || r.downloads >= downloadsPerRun || r.inARow >= failuresInARow || r.allRefused()
}

func (r *runState) allRefused() bool { return len(r.refused) > 0 && len(r.refused) >= r.providers }

func (r *runState) failed() {
	r.failures++
	r.inARow++
}

type walker func(ctx context.Context, categoryID, afterID int64, limit int) ([]WantedFile, int64, error)

func (j *Job) library(ctx context.Context, profile settings.SubtitleProfile, run *runState, list walker, cursor *map[int64]int64, handle func(context.Context, settings.SubtitleProfile, WantedFile, *runState) error) error {
	after := j.resumeAt(*cursor, profile.CategoryID)
	for !run.finished() {
		found, next, err := list(ctx, profile.CategoryID, after, pagePerRead)
		if err != nil {
			return err
		}
		for _, wanted := range found {
			if err := handle(ctx, profile, wanted, run); err != nil {
				return err
			}
			after = wanted.File.MediaObjectID
			if run.finished() {
				j.remember(cursor, profile.CategoryID, after)
				return nil
			}
		}
		if next == 0 {
			j.remember(cursor, profile.CategoryID, 0)
			return nil
		}
		after = next
	}
	j.remember(cursor, profile.CategoryID, after)
	return nil
}

func (j *Job) file(ctx context.Context, profile settings.SubtitleProfile, wanted WantedFile, run *runState) error {
	tracks := wanted.File.Tracks
	for _, want := range wanted.Missing {
		if run.finished() {
			return nil
		}
		track, fetched, err := j.fetchBest(ctx, wanted.File, subtitleWant{want.Language, want.Forced}, wanted.Policy, profile.MinScore, run,
			func(best Candidate) (library.SubtitleTrack, error) {
				return j.Fetcher.Fetch(ctx, wanted.File, best, tracks)
			})
		if err != nil {
			return err
		}
		if fetched {
			tracks = append(tracks, track)
		}
	}
	return nil
}

// upgrade searches again for each Solarr-downloaded sidecar a better score could replace and swaps it when one wins strictly.
func (j *Job) upgrade(ctx context.Context, profile settings.SubtitleProfile, wanted WantedFile, run *runState) error {
	tracks := wanted.File.Tracks
	for _, old := range wanted.Weak {
		if run.finished() {
			return nil
		}
		// A kind the profile does not ask for first is replaced by one it does, whatever the scores.
		better := !wanted.Policy.Preferred(old.HearingImpaired)
		least := max(profile.MinScore, old.Score+1)
		if better {
			least = profile.MinScore
		}
		track, fetched, err := j.fetchBest(ctx, wanted.File, subtitleWant{old.Language, old.Forced}, wanted.Policy, least, run,
			func(best Candidate) (library.SubtitleTrack, error) {
				best.Better = better && wanted.Policy.Preferred(best.HearingImpaired)
				return j.Fetcher.Upgrade(ctx, wanted.File, best, tracks, old)
			})
		if err != nil {
			return err
		}
		if fetched {
			tracks = append(slices.DeleteFunc(slices.Clone(tracks), func(one library.SubtitleTrack) bool { return one.Sidecar && one.FileName == old.FileName }), track)
		}
	}
	return nil
}

// fetchBest searches one wanted subtitle and places the best that reaches minScore; a provider that refuses the download
// is left out for the rest of the run and the next best is taken.
func (j *Job) fetchBest(ctx context.Context, file library.VideoFile, want subtitleWant, policy subtitlefile.Policy, minScore int, run *runState,
	place func(Candidate) (library.SubtitleTrack, error)) (library.SubtitleTrack, bool, error) {
	if err := ctx.Err(); err != nil {
		return library.SubtitleTrack{}, false, err
	}
	run.searches++
	candidates, failed, err := j.Fetcher.Search(ctx, file, want.Language, want.Forced, policy)
	if err != nil {
		return library.SubtitleTrack{}, false, err
	}
	if len(failed) > 0 && len(candidates) == 0 {
		run.failed()
		return library.SubtitleTrack{}, false, nil
	}
	for {
		candidates = slices.DeleteFunc(candidates, func(one Candidate) bool { return run.refused[one.Provider] })
		best, ok := Best(candidates, minScore)
		if !ok {
			return library.SubtitleTrack{}, false, nil
		}
		track, err := place(best)
		switch {
		case err == nil:
			run.downloads++
			run.inARow = 0
			return track, true, nil
		case errors.Is(err, subtitleprovider.ErrUnauthorized):
			run.refused[best.Provider] = true
			j.Logger.WarnContext(ctx, "subtitle provider refused the download; left out of this run", slog.String("provider", best.Provider))
		case errors.Is(err, ErrExists):
			// Something of that name is already there; the next probe records it.
			return library.SubtitleTrack{}, false, nil
		default:
			run.failed()
			j.Logger.WarnContext(ctx, "subtitle download failed", slog.Int64("media_object_id", file.MediaObjectID), slog.Any("error", err))
			return library.SubtitleTrack{}, false, nil
		}
	}
}

// MissingCounters keeps how many videos of a library lack each wanted subtitle language.
type MissingCounters interface {
	RecordMissing(ctx context.Context, categoryID, at int64, figures map[string]int64) error
}

// Recount walks every library's videos and stores how many lack each wanted language; a library whose profile is off or
// has none is cleared. It reads only, so safe mode runs it too.
func (j *Job) Recount(ctx context.Context) error {
	if j.Counts == nil {
		return nil
	}
	profiles, err := j.Profiles.SubtitleProfiles(ctx)
	if err != nil {
		return err
	}
	for _, profile := range profiles {
		counts, err := j.Lister.CountMissing(ctx, profile.CategoryID)
		if err != nil {
			return err
		}
		if err := j.Counts.RecordMissing(ctx, profile.CategoryID, j.Clock.Now().Unix(), counts); err != nil {
			return err
		}
	}
	return nil
}

// Enqueue submits one run; a second while one waits is the same work.
func Enqueue(ctx context.Context, queue *jobs.Queue) (jobs.EnqueueResult, error) {
	return queue.Enqueue(ctx, jobs.Request{Type: JobType, ActionKey: string(JobType), Priority: jobs.PriorityLow})
}
