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
	// perRun bounds one run so a first pass over a big library is spread over several.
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
	// Posters, backdrops and logos first, then what Discover shows now, then the photos of everyone credited.
	var missing []fetch
	for _, group := range [][]string{set.Posters, set.Backdrops, set.Logos} {
		for _, address := range group {
			if !j.config.Cache.Stored(address) {
				missing = append(missing, fetch{address: address, keep: true})
			}
		}
	}
	for _, address := range suggestions {
		if !j.config.Cache.Stored(address) && !j.config.Cache.Cached(address) {
			missing = append(missing, fetch{address: address})
		}
	}
	for _, address := range set.Photos {
		if !j.config.Cache.Stored(address) {
			missing = append(missing, fetch{address: address, keep: true})
		}
	}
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
	for _, err := range outcomes {
		switch {
		case err == nil:
			fetched++
		case ctx.Err() == nil:
			bad++
		}
	}
	j.logger.Info("pictures fetched", slog.String("media_type", j.config.MediaType),
		slog.Int("fetched", fetched), slog.Int("failed", bad), slog.Int("still_missing", total-fetched-bad))
	return ctx.Err()
}
