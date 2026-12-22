package music

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
)

// RecordingCreditsJobType asks MusicBrainz who composed, produced and engineered the albums of Navidrome libraries.
const RecordingCreditsJobType = jobs.Type("music.recording_credits")

// RecordingCreditsDefinition runs in the background; each release is asked once.
var RecordingCreditsDefinition = jobs.Definition{
	Name: "Fetching recording credits",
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
	ReleaseCredits(ctx context.Context, priority musicbrainz.Priority, releaseMBID string) ([]musicbrainz.Credit, error)
}

// RecordingCreditsJob keeps the credits the tag writer's Navidrome profile writes.
type RecordingCreditsJob struct {
	Credits library.RecordingCredits
	Source  CreditSource
	Roots   func(ctx context.Context) ([]TagRoot, error)
	Logger  *slog.Logger
}

// Run implements jobs.Handler; what one run leaves, the next takes up.
func (j RecordingCreditsJob) Run(ctx context.Context, _ jobs.Job) error {
	roots, err := j.Roots(ctx)
	if err != nil {
		return err
	}
	var ids []int64
	for _, root := range roots {
		if root.Options.Navidrome {
			ids = append(ids, root.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	asked, failures := 0, 0
	for after := int64(0); asked < recordingCreditsPerRun; {
		works, err := j.Credits.ToAsk(ctx, ProviderRelease, ids, after, recordingCreditsPage)
		if err != nil || len(works) == 0 {
			return err
		}
		for _, work := range works {
			after = work.WorkID
			if asked >= recordingCreditsPerRun {
				break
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
			credits := make([]library.RecordingCredit, len(found))
			for i, credit := range found {
				credits[i] = library.RecordingCredit(credit)
			}
			if err := j.Credits.Answer(ctx, work, credits); err != nil {
				return err
			}
			asked++
		}
	}
	return nil
}

// EnqueueRecordingCredits submits one run; a second while one waits is the same work.
func EnqueueRecordingCredits(ctx context.Context, queue *jobs.Queue) (jobs.EnqueueResult, error) {
	return queue.Enqueue(ctx, jobs.Request{Type: RecordingCreditsJobType, ActionKey: string(RecordingCreditsJobType), Priority: jobs.PriorityLow})
}
