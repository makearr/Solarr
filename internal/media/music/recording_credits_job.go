package music

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
)

// RecordingCreditsJobType asks MusicBrainz who made the albums of Navidrome and classical libraries, and what they perform.
const RecordingCreditsJobType = jobs.Type("music.recording_credits")

// RecordingCreditsDefinition runs in the background; each release is asked once.
var RecordingCreditsDefinition = jobs.Definition{
	Name: "Fetching recording credits and names",
	Type: RecordingCreditsJobType, Pool: jobs.PoolMetadata, Mutating: true, MaxAttempts: 2,
}

// recordingCreditsPerRun and recordingCreditsFailures bound one run; a failing source must not be asked 500 times.
const (
	recordingCreditsPerRun   = 500
	recordingCreditsPage     = 100
	recordingCreditsFailures = 5
)

// CreditSource answers one release's credits.
type CreditSource interface {
	ReleaseCredits(ctx context.Context, priority musicbrainz.Priority, releaseMBID string) (musicbrainz.Making, error)
}

// RecordingCreditsJob keeps the credits and compositions the tag writer and an album's page read.
type RecordingCreditsJob struct {
	Credits library.RecordingCredits
	Source  CreditSource
	Roots   func(ctx context.Context) ([]TagRoot, error)
	Logger  *slog.Logger
	// Names also asks for the names of libraries that want other than the original ones; nil asks none.
	Names *NameFetch
}

// Run implements jobs.Handler; what one run leaves, the next takes up.
func (j RecordingCreditsJob) Run(ctx context.Context, _ jobs.Job) error {
	roots, err := j.Roots(ctx)
	if err != nil {
		return err
	}
	if j.Names != nil {
		if err := j.Names.run(ctx, roots); err != nil {
			return err
		}
	}
	// Every album of a Navidrome or all-classical root is asked; of the others only those of a classical genre.
	var every, byGenre []int64
	for _, root := range roots {
		switch {
		case root.Options.Navidrome || root.Options.Classical == settings.ClassicalOn:
			every = append(every, root.ID)
		case root.Options.Classical == settings.ClassicalAuto:
			byGenre = append(byGenre, root.ID)
		}
	}
	asked := 0
	if len(every) > 0 {
		if err := j.ask(ctx, every, false, &asked); err != nil {
			return err
		}
	}
	if len(byGenre) > 0 {
		return j.ask(ctx, byGenre, true, &asked)
	}
	return nil
}

// ask reads the releases of the roots' works not asked yet, adding to what this run has asked.
func (j RecordingCreditsJob) ask(ctx context.Context, ids []int64, classicalOnly bool, asked *int) error {
	failures := 0
	for after := int64(0); *asked < recordingCreditsPerRun; {
		works, err := j.Credits.ToAsk(ctx, ProviderRelease, ids, after, recordingCreditsPage)
		if err != nil || len(works) == 0 {
			return err
		}
		for _, work := range works {
			after = work.WorkID
			if *asked >= recordingCreditsPerRun {
				break
			}
			if classicalOnly && !classicalApplies(settings.ClassicalAuto, work.Genres) {
				continue
			}
			found, err := j.Source.ReleaseCredits(ctx, musicbrainz.PriorityBackfill, work.ReleaseID)
			// A release MusicBrainz no longer has is answered: nobody is credited.
			if err != nil && !errors.Is(err, musicbrainz.ErrNotFound) {
				if failures++; ctx.Err() != nil || failures >= recordingCreditsFailures {
					return fmt.Errorf("music: recording credits: %w", err)
				}
				j.Logger.WarnContext(ctx, "recording credits not read", slog.String("release", work.ReleaseID), slog.Any("error", err))
				continue
			}
			failures = 0
			credits := make([]library.RecordingCredit, len(found.Credits))
			for i, credit := range found.Credits {
				credits[i] = library.RecordingCredit(credit)
			}
			compositions := make([]library.RecordingWork, len(found.Works))
			for i, composed := range found.Works {
				compositions[i] = library.RecordingWork(composed)
			}
			if err := j.Credits.Answer(ctx, work, credits, compositions); err != nil {
				return err
			}
			*asked++
		}
	}
	return nil
}

// EnqueueRecordingCredits submits one run; a second while one waits is the same work.
func EnqueueRecordingCredits(ctx context.Context, queue *jobs.Queue) (jobs.EnqueueResult, error) {
	return queue.Enqueue(ctx, jobs.Request{Type: RecordingCreditsJobType, ActionKey: string(RecordingCreditsJobType), Priority: jobs.PriorityLow})
}
