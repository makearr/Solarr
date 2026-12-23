package app

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// pictureDelay lets the other work of a scan or refresh land before the pictures are fetched, and lets every job that
// finishes within it share one fetch (the queue keeps one per type).
const pictureDelay = 30 * time.Second

// pictureSweepGap keeps a burst of finished scans and refreshes to one picture sweep per half hour; the scheduled sweep is the catch-up.
const pictureSweepGap = 30 * time.Minute

// artworkJobsAfter are the picture sweeps a finished job asks for: a scan, rescan or metadata job may have identified
// works, so each held type's sweep is queued once, except a type that queues its pictures itself.
func artworkJobsAfter(pool jobs.Pool, jobType jobs.Type, held []string, ownsPictures func(string) bool) []jobs.Type {
	switch pool {
	case jobs.PoolScan, jobs.PoolRescan, jobs.PoolMetadata, jobs.PoolImport:
	default:
		return nil
	}
	// A sweep finishing must not queue the others, or they would queue each other for ever.
	if strings.HasSuffix(string(jobType), ".artwork") {
		return nil
	}
	var wanted []jobs.Type
	for _, mediaType := range held {
		if !ownsPictures(mediaType) {
			wanted = append(wanted, jobs.Type(mediaType+".artwork"))
		}
	}
	return wanted
}

// fetchPicturesAfter queues the picture sweeps for the types the libraries hold, in the background and a moment from
// now, so a work identified here has its pictures in the cache before anyone opens it; the scheduled sweep is the catch-up.
func (p *process) fetchPicturesAfter(jobType string) {
	definition, found := p.jobRegistry.Lookup(jobs.Type(jobType))
	if !found {
		return
	}
	var held []string
	seen := map[string]bool{}
	for _, category := range p.cache.Snapshot().Categories() {
		if !seen[category.MediaType] {
			seen[category.MediaType] = true
			held = append(held, category.MediaType)
		}
	}
	runAfter := clock.NewSystem().Now().Add(pictureDelay)
	owns := map[string]bool{}
	for _, descriptor := range p.media.Descriptors() {
		owns[string(descriptor.Key)] = descriptor.FetchesOwnPictures
	}
	for _, sweep := range artworkJobsAfter(definition.Pool, jobs.Type(jobType), held, func(mediaType string) bool { return owns[mediaType] }) {
		if _, registered := p.jobRegistry.Lookup(sweep); !registered {
			continue
		}
		if _, err := p.queue.Enqueue(context.Background(), jobs.Request{Type: sweep, ActionKey: string(sweep), Priority: jobs.PriorityLow, RunAfter: runAfter, MinGap: pictureSweepGap}); err != nil {
			p.logger.Warn("enqueue the pictures of identified works", slog.String("sweep", string(sweep)), slog.Any("error", err))
		}
	}
}
