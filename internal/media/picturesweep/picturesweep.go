// Package picturesweep keeps the posters, organisation logos and credited people's photos a library of one media type shows,
// and the pictures of its Discover suggestions, in the picture cache, so a picture fetched when it is first seen does not cost the viewer the CDN's latency.
package picturesweep

import (
	"context"
	"log/slog"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/platform/parallel"
)

const (
	// perRun is one run's chunk; a sweep with more left queues itself again, so other work gets a turn between.
	perRun = 1500
	// workers fetch side by side: a provider's CDN answers in about 0.7 s, so one at a time is seven posters a second at best.
	workers = 6
	// maxPhotos bounds the credited people whose photo is kept ready, newest works first.
	maxPhotos = 250000
	// maxSuggestions bounds the Discover suggestions whose picture is kept ready.
	maxSuggestions = 2000
)

// Reader lists the picture addresses of a media type's works, organisations and billed-first people.
type Reader interface {
	PictureAddressesOf(ctx context.Context, mediaType, organisationKind string, maxPhotos int) (library.PictureSet, error)
}

// SuggestionReader is a Reader that also lists the pictures of the Discover suggestions of the media type's libraries.
type SuggestionReader interface {
	SuggestionPicturesOf(ctx context.Context, mediaType string, limit int) ([]string, error)
}

// Cache is the provider picture cache as the sweep needs it. A library item's picture is adopted into the kept store; a
// suggestion's only goes to the cache the budget may evict.
type Cache interface {
	Stored(address string) bool
	Cached(address string) bool
	Adopt(ctx context.Context, address string) (string, error)
	Ensure(ctx context.Context, address string) (string, error)
}

// Patience remembers the pictures that could not be fetched, so a sweep tries each again only after a day, a week, a month.
// A Cache that also implements it is asked; one that does not is tried for every missing picture on every pass.
type Patience interface {
	// Waiting answers whether an address is not to be tried yet.
	Waiting(ctx context.Context, scope string) (func(address string) bool, error)
	Failed(ctx context.Context, scope string, addresses []string) error
	Fetched(ctx context.Context, scope string, addresses []string) error
}

// Follower hears how far a sweep is; a Cache that implements it is told, and asked to run the type's sweep again while
// pictures are left.
type Follower interface {
	Progress(ctx context.Context, mediaType string, wanted, missing int)
	Again(ctx context.Context, mediaType string)
}

// Config is what a Job needs; OrganisationKind is the organisations whose logos are shown (networks, studios).
type Config struct {
	MediaType        string
	OrganisationKind string
	Reader           Reader
	Cache            Cache
	Logger           *slog.Logger
}

// Job fetches what the cache lacks, posters first.
type Job struct {
	config Config
	logger *slog.Logger
}

// New builds the handler; Logger is optional.
func New(config Config) *Job {
	logger := config.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &Job{config: config, logger: logger}
}

// fetch is one missing picture; keep says it belongs to a library item and is adopted into the kept store.
type fetch struct {
	address string
	keep    bool
}

// Run fetches what is missing, posters first, at most perRun pictures.
func (j *Job) Run(ctx context.Context, _ jobs.Job) error {
	set, err := j.config.Reader.PictureAddressesOf(ctx, j.config.MediaType, j.config.OrganisationKind, maxPhotos)
	if err != nil {
		return err
	}
	var suggestions []string
	if reader, able := j.config.Reader.(SuggestionReader); able {
		if suggestions, err = reader.SuggestionPicturesOf(ctx, j.config.MediaType, maxSuggestions); err != nil {
			return err
		}
	}
	patience, patient := j.config.Cache.(Patience)
	scope := j.config.MediaType + ".artwork"
	waiting := func(string) bool { return false }
	if patient {
		if waiting, err = patience.Waiting(ctx, scope); err != nil {
			return err
		}
	}
	backedOff := 0
	// A picture that failed lately is left alone until its time comes (see Patience).
	due := func(address string) bool {
		if waiting(address) {
			backedOff++
			return false
		}
		return true
	}
	// Posters, backdrops and logos first, then what Discover shows now, then the photos of everyone credited.
	var missing []fetch
	for _, group := range [][]string{set.Posters, set.Backdrops, set.Logos} {
		for _, address := range group {
			if !j.config.Cache.Stored(address) && due(address) {
				missing = append(missing, fetch{address: address, keep: true})
			}
		}
	}
	for _, address := range suggestions {
		if !j.config.Cache.Stored(address) && !j.config.Cache.Cached(address) && due(address) {
			missing = append(missing, fetch{address: address})
		}
	}
	for _, address := range set.Photos {
		if !j.config.Cache.Stored(address) && due(address) {
			missing = append(missing, fetch{address: address, keep: true})
		}
	}
	wanted := len(set.Posters) + len(set.Backdrops) + len(set.Logos) + len(set.Photos) + len(suggestions)
	total := len(missing)
	if len(missing) > perRun {
		missing = missing[:perRun]
	}
	fetched, bad := 0, 0
	outcomes := parallel.Do(ctx, len(missing), workers, func(ctx context.Context, index int) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		var err error
		if missing[index].keep {
			_, err = j.config.Cache.Adopt(ctx, missing[index].address)
		} else {
			_, err = j.config.Cache.Ensure(ctx, missing[index].address)
		}
		return err
	})
	var worked, broken []string
	for index, err := range outcomes {
		switch {
		case err == nil:
			fetched++
			worked = append(worked, missing[index].address)
		case ctx.Err() == nil:
			bad++
			broken = append(broken, missing[index].address)
		}
	}
	if patient {
		// What the shutdown cut short is not a failure; the next pass fetches it.
		if err := patience.Fetched(ctx, scope, worked); err != nil {
			j.logger.Warn("pictures fetched not remembered", slog.Any("error", err))
		}
		if err := patience.Failed(ctx, scope, broken); err != nil {
			j.logger.Warn("pictures failed not remembered", slog.Any("error", err))
		}
	}
	j.logger.Info("pictures fetched", slog.String("media_type", j.config.MediaType),
		slog.Int("fetched", fetched), slog.Int("failed", bad), slog.Int("waiting_to_retry", backedOff),
		slog.Int("still_missing", total-fetched-bad))
	if follower, follows := j.config.Cache.(Follower); follows && ctx.Err() == nil {
		follower.Progress(ctx, j.config.MediaType, wanted, total-fetched+backedOff)
		// A chunk that fetched nothing has no reason to think the next would.
		if total > len(missing) && fetched > 0 {
			follower.Again(ctx, j.config.MediaType)
		}
	}
	return ctx.Err()
}
