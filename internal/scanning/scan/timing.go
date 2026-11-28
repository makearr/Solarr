package scan

import (
	"log/slog"
	"sync/atomic"
	"time"
)

// slowDirectory is how long identifying one batch may take before it is named in the log.
const slowDirectory = 30 * time.Second

// timing is where one run of a sweep spent its time, summed over the batches that ran side by side.
type timing struct {
	diskWait, probing, identifying atomic.Int64
	batches, files                 atomic.Int64
	// listing and handOn are the walk's own two waits, one after another: for a listing, and to give a batch away.
	listing, handOn atomic.Int64
}

// logTiming says where a run's time went: a slow scan is either the disk or the providers, and nothing else shows which.
func (j *Job) logTiming(rootFolderID int64, spent *timing, began time.Time) {
	if spent.batches.Load() == 0 {
		return
	}
	seconds := func(v *atomic.Int64) time.Duration { return time.Duration(v.Load()).Round(time.Second) }
	j.logger.Info("library scan timing", slog.Int64("root_folder_id", rootFolderID),
		slog.Int64("files", spent.files.Load()), slog.Int64("batches", spent.batches.Load()),
		slog.Duration("elapsed", j.clock.Now().Sub(began).Round(time.Second)),
		slog.Duration("walk_waiting_for_listings", seconds(&spent.listing)), slog.Duration("walk_waiting_to_hand_on", seconds(&spent.handOn)),
		slog.Duration("waiting_for_disk", seconds(&spent.diskWait)), slog.Duration("probing", seconds(&spent.probing)),
		slog.Duration("identifying", seconds(&spent.identifying)))
}
