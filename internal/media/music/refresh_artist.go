package music

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

// RefreshArtistJobType is the artist page's "Refresh metadata" (asked for 2026-09-19).
const RefreshArtistJobType = jobs.Type("music.refresh_artist")

// RefreshArtistDefinition runs beside enrichment: the same provider, the refresh lane.
var RefreshArtistDefinition = jobs.Definition{
	Name: "Refreshing an artist",
	Type: RefreshArtistJobType, Pool: jobs.PoolMetadata, Mutating: true, MaxAttempts: 2,
}

// RefreshArtistPayload names the artist.
type RefreshArtistPayload struct {
	PersonID int64 `json:"person_id"`
}

// EnqueueRefreshArtist asks for one artist's metadata again; a second click while one runs is folded in.
func EnqueueRefreshArtist(ctx context.Context, queue *jobs.Queue, personID int64) (jobs.EnqueueResult, error) {
	return enqueueRefreshArtist(ctx, queue, personID, jobs.PriorityNormal)
}

// EnqueueRefreshArtistNow is the refresh of an artist whose page someone has open: ahead of the background sweeps.
func EnqueueRefreshArtistNow(ctx context.Context, queue *jobs.Queue, personID int64) (jobs.EnqueueResult, error) {
	return enqueueRefreshArtist(ctx, queue, personID, jobs.PriorityInteractive)
}

func enqueueRefreshArtist(ctx context.Context, queue *jobs.Queue, personID int64, priority jobs.Priority) (jobs.EnqueueResult, error) {
	payload, err := json.Marshal(RefreshArtistPayload{PersonID: personID})
	if err != nil {
		return jobs.EnqueueResult{}, err
	}
	return queue.Enqueue(ctx, jobs.Request{
		Type: RefreshArtistJobType, ActionKey: fmt.Sprintf("%s:%d", RefreshArtistJobType, personID),
		Priority: priority, Payload: payload,
	})
}

// RefreshArtistJob runs EnrichJob.RefreshArtist for one person.
type RefreshArtistJob struct{ Enrich *EnrichJob }

func (j RefreshArtistJob) Run(ctx context.Context, job jobs.Job) error {
	var payload RefreshArtistPayload
	if err := json.Unmarshal(job.Payload, &payload); err != nil {
		return jobs.Terminalf("refresh_artist.payload", string(job.Type), err)
	}
	return j.Enrich.RefreshArtist(ctx, payload.PersonID, true)
}

// RefreshArtistsJobType is the scheduled refresh of monitored artists (answered 2026-09-24).
const RefreshArtistsJobType = jobs.Type("music.refresh_artists")

// RefreshArtistsDefinition is background work on the refresh lane.
var RefreshArtistsDefinition = jobs.Definition{
	Name: "Refreshing artists",
	Type: RefreshArtistsJobType, Pool: jobs.PoolMetadata, Mutating: true, MaxAttempts: 1,
}

// Each run refreshes at most this many artists, those not refreshed for refreshArtistsAge first,
// so a large library is covered over several runs without one run holding the lane for hours.
const (
	refreshArtistsBatch = 100
	refreshArtistsAge   = 6 * 24 * time.Hour
	// refreshArtistsRetry is how long an artist whose refresh failed waits for the next scheduled one.
	refreshArtistsRetry = 6 * time.Hour
)

// RefreshArtistsJob is Sonarr's periodic "Refresh Series" for music: a scheduled, not manual,
// refresh, so each library's "Rescan after refresh" applies as Sonarr's does.
type RefreshArtistsJob struct{ Enrich *EnrichJob }

func (j RefreshArtistsJob) Run(ctx context.Context, _ jobs.Job) error {
	due, err := j.Enrich.people.ArtistsDueRefresh(ctx, j.Enrich.clock.Now().Add(-refreshArtistsAge).Unix(), refreshArtistsBatch)
	if err != nil {
		return err
	}
	fresh, err := j.Enrich.people.ArtistsWithFreshRelease(ctx, j.Enrich.clock.Now())
	if err != nil {
		return err
	}
	for _, personID := range due {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		artistCtx := ctx
		// An artist with an album out or coming is new content: read ahead of the background sweep.
		if fresh[personID] {
			artistCtx = httpx.WithPriorityAtLeast(ctx, httpx.PriorityFresh)
		}
		if err := j.Enrich.RefreshArtist(artistCtx, personID, false); err != nil {
			j.Enrich.logger.WarnContext(ctx, "scheduled artist refresh failed", slog.Int64("person_id", personID), slog.Any("error", err))
			// A failed artist is asked again in refreshArtistsRetry, not first in every run until it works.
			retryAt := j.Enrich.clock.Now().Add(refreshArtistsRetry - refreshArtistsAge).Unix()
			if err := j.Enrich.people.RecordRefresh(ctx, personID, retryAt); err != nil {
				j.Enrich.logger.WarnContext(ctx, "scheduled artist refresh: retry not recorded", slog.Int64("person_id", personID), slog.Any("error", err))
			}
		}
	}
	j.Enrich.logger.Info("scheduled artist refresh finished", slog.Int("artists", len(due)))
	return nil
}

// refreshAlbums fetches each album again past the cache -- credits, genres, description -- and has
// their folders rescanned as the library's "Rescan after refresh" says. Answers the albums refreshed.
func (j *EnrichJob) refreshAlbums(ctx, fresh context.Context, workIDs []int64, manual bool) (refreshed []int64, failure error, err error) {
	var answers []albumAnswer
	asked := 0
	var firstFailure error
	artists := newArtistMemo()
	for _, workID := range workIDs {
		if ctx.Err() != nil {
			return refreshed, nil, ctx.Err()
		}
		releaseGroupMBID, ok, err := j.identity.WorkExternalID(ctx, workID, ProviderReleaseGroup)
		if err != nil || !ok {
			continue
		}
		asked++
		library := j.workLibrary(ctx, workID)
		rg, _, err := j.provider.Album(musicbrainz.ForLibrary(fresh, library), musicbrainz.PriorityRefresh, releaseGroupMBID, "")
		if err != nil {
			j.logger.WarnContext(ctx, "refresh: album not refreshed", slog.Int64("work_id", workID), slog.Any("error", err))
			if firstFailure == nil {
				firstFailure = err
			}
			continue
		}
		j.enrichCreditsAndGenres(musicbrainz.ForLibrary(ctx, library), workID, rg, artists)
		refreshed = append(refreshed, workID)
		answers = append(answers, albumAnswer{rg: rg})
	}
	j.describeAlbums(ctx, answers)
	for index, workID := range refreshed {
		j.enrichDescription(ctx, workID, answers[index])
	}
	if j.realigner != nil && len(refreshed) > 0 {
		if err := j.realigner.RealignWorks(ctx, refreshed, manual); err != nil {
			j.logger.WarnContext(ctx, "refresh: rescan failed", slog.Any("error", err))
		}
	}
	// Fewer than half of the albums answering says the provider, not the albums, is the matter.
	if len(refreshed)*2 < asked {
		failure = firstFailure
	}
	return refreshed, failure, nil
}

// RefreshAlbum is RefreshArtist for one album: Radarr's per-item "Refresh" (asked 2026-09-30).
func (j *EnrichJob) RefreshAlbum(ctx context.Context, workID int64) error {
	refreshed, failure, err := j.refreshAlbums(ctx, musicbrainz.WithFresh(ctx), []int64{workID}, true)
	if err != nil {
		return err
	}
	if failure != nil {
		return fmt.Errorf("music: refresh album %d: %w", workID, failure)
	}
	j.logger.Info("album refreshed", slog.Int64("work_id", workID), slog.Bool("found", len(refreshed) == 1))
	return nil
}

// RefreshAlbumJobType refreshes one album from the library's lists.
const RefreshAlbumJobType = jobs.Type("music.refresh_album")

// RefreshAlbumDefinition shares the metadata lane with the artist refresh.
var RefreshAlbumDefinition = jobs.Definition{
	Name: "Refreshing an album",
	Type: RefreshAlbumJobType, Pool: jobs.PoolMetadata, Mutating: true, MaxAttempts: 2,
}

// RefreshAlbumPayload names the album.
type RefreshAlbumPayload struct {
	WorkID int64 `json:"work_id"`
}

// EnqueueRefreshAlbum asks for one album's metadata again; a second click while one runs is folded in.
func EnqueueRefreshAlbum(ctx context.Context, queue *jobs.Queue, workID int64) (jobs.EnqueueResult, error) {
	payload, err := json.Marshal(RefreshAlbumPayload{WorkID: workID})
	if err != nil {
		return jobs.EnqueueResult{}, err
	}
	return queue.Enqueue(ctx, jobs.Request{
		Type: RefreshAlbumJobType, ActionKey: fmt.Sprintf("%s:%d", RefreshAlbumJobType, workID),
		Priority: jobs.PriorityNormal, Payload: payload,
	})
}

// RefreshAlbumJob runs EnrichJob.RefreshAlbum for one album.
type RefreshAlbumJob struct{ Enrich *EnrichJob }

func (j RefreshAlbumJob) Run(ctx context.Context, job jobs.Job) error {
	var payload RefreshAlbumPayload
	if err := json.Unmarshal(job.Payload, &payload); err != nil {
		return jobs.Terminalf("refresh_album.payload", string(job.Type), err)
	}
	return j.Enrich.RefreshAlbum(ctx, payload.WorkID)
}

// RefreshArtist fetches one artist's details, image and albums again, past the metadata cache,
// then has their folders rescanned as the library's "Rescan after refresh" says for a manual or
// a scheduled refresh.
func (j *EnrichJob) RefreshArtist(ctx context.Context, personID int64, manual bool) error {
	artistMBID, found, err := j.people.ExternalIDFor(ctx, personID, ProviderArtist)
	if err != nil {
		return fmt.Errorf("music: refresh artist %d: %w", personID, err)
	}
	if !found {
		return fmt.Errorf("music: refresh artist %d: no %s id to refresh from", personID, ProviderArtist)
	}
	fresh := musicbrainz.WithFresh(j.forPerson(ctx, personID))

	// The artist counts as refreshed only when the provider answered; the rest of the work is done either way.
	failure := j.refreshDetails(fresh, personID, artistMBID)
	// The new discography lands in the cache; the next subscription expansion reads it from there.
	if _, err := j.provider.ArtistReleaseGroups(fresh, musicbrainz.PriorityRefresh, artistMBID); err != nil {
		j.logger.WarnContext(ctx, "artist refresh: discography not refreshed", slog.Int64("person_id", personID), slog.Any("error", err))
		if !errors.Is(err, musicbrainz.ErrNotFound) && !errors.Is(err, musicbrainz.ErrNoCapableSource) && failure == nil {
			failure = err
		}
	}

	works, err := j.people.Discography(ctx, personID, CreditRoleArtist)
	if err != nil {
		return fmt.Errorf("music: refresh artist %d: discography: %w", personID, err)
	}
	workIDs := make([]int64, len(works))
	for index, work := range works {
		workIDs[index] = work.ID
	}
	refreshed, albumFailure, err := j.refreshAlbums(ctx, fresh, workIDs, manual)
	if err != nil {
		return err
	}
	if failure == nil {
		failure = albumFailure
	}
	if failure != nil {
		return fmt.Errorf("music: refresh artist %d: the provider did not answer: %w", personID, failure)
	}
	if err := j.people.RecordRefresh(ctx, personID, j.clock.Now().Unix()); err != nil {
		return fmt.Errorf("music: refresh artist %d: %w", personID, err)
	}
	j.logger.Info("artist refreshed", slog.Int64("person_id", personID), slog.Int("albums", len(refreshed)))
	return nil
}

// refreshDetails is the backfill's own details-and-picture pass for one artist; without a Wikidata
// source it refreshes the details alone, never recording that the artist has no picture.
func (j *EnrichJob) refreshDetails(ctx context.Context, personID int64, artistMBID string) error {
	if j.artworks != (library.Artworks{}) && j.wikidataOn() {
		if j.backfillOne(ctx, library.PersonArtworkCandidate{PersonID: personID, ArtistMBID: artistMBID}) == backfillFailed {
			j.logger.WarnContext(ctx, "artist refresh: details not refreshed", slog.Int64("person_id", personID))
			return errArtistDetails
		}
		return nil
	}
	artist, err := j.provider.Artist(ctx, musicbrainz.PriorityRefresh, artistMBID)
	if err != nil {
		j.logger.WarnContext(ctx, "artist refresh: details not refreshed", slog.Int64("person_id", personID), slog.Any("error", err))
		if errors.Is(err, musicbrainz.ErrNotFound) {
			return nil
		}
		return err
	}
	j.linkWikidata(ctx, personID, artist.WikidataQID)
	if err := j.people.BackfillDetails(ctx, personID, library.PersonIdentity{
		Name: artist.Name, Disambiguation: artist.Disambiguation,
		Kind: artist.Type, Gender: artist.Gender, Country: artist.Country, Born: artist.Born, Died: artist.Died,
	}); err != nil {
		j.logger.WarnContext(ctx, "artist refresh: details not saved", slog.Int64("person_id", personID), slog.Any("error", err))
	}
	return nil
}

// errArtistDetails is the backfill's own answer that an artist's details could not be read; its cause is logged there.
var errArtistDetails = errors.New("artist details not read")
