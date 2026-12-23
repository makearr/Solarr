package scan

import (
	"context"
	"log/slog"
	"time"

	"github.com/makearr/Solarr/internal/db/settings"
)

// departures marks the files a directory that was just listed in full no longer holds; a directory read completely is
// evidence about its own files and nothing else (section 10.4).
type departures struct {
	job    *Job
	root   settings.RootFolder
	marked int
	at     time.Time
	// refused is set when one run would mark more than massVanishFloor files: a person decides, a full scan can.
	refused bool
}

func (d *departures) read(ctx context.Context, directory string, listed []string) error {
	if d.refused || !d.root.Online {
		return nil
	}
	gone, err := d.job.physical.PathsGoneFromDirectory(ctx, d.root.ID, directory, listed)
	if err != nil {
		return err
	}
	return d.mark(ctx, gone)
}

func (d *departures) mark(ctx context.Context, gone []int64) error {
	if len(gone) == 0 {
		return nil
	}
	if d.marked+len(gone) > massVanishFloor {
		d.refused = true
		d.job.logger.Error("folders changed on disk lost more files than a scan of changed folders will mark missing; "+
			"run a full scan of the root folder to settle it",
			slog.Int64("root_folder_id", d.root.ID), slog.Int("files", d.marked+len(gone)))
		return nil
	}
	if d.at.IsZero() {
		d.at = d.job.clock.Now()
	}
	marked, err := d.job.physical.MarkPathsMissing(ctx, d.root.ID, gone, d.at)
	d.marked += marked
	return err
}

// vanished handles a directory that no longer exists: every file below it is gone, unless the whole root looks unmounted.
func (d *departures) vanished(ctx context.Context, directory string) error {
	if directory == "" || d.refused || !d.root.Online || !d.job.sweeper.HasEntries(d.root.Path) {
		return nil
	}
	below, err := d.job.physical.PresentPathsBelow(ctx, d.root.ID, directory)
	if err != nil {
		return err
	}
	gone := make([]int64, len(below))
	for index, file := range below {
		gone[index] = file.ID
	}
	return d.mark(ctx, gone)
}

// finish runs the media type's housekeeping for what was marked, as the full sweep does.
func (d *departures) finish(ctx context.Context, sweep Sweep, categoryID int64) {
	if d.marked == 0 {
		return
	}
	d.job.logger.Info("library paths marked missing",
		slog.Int64("root_folder_id", d.root.ID), slog.Int("marked", d.marked))
	if sweep.Housekeeping == nil {
		return
	}
	outcome := SweepOutcome{MissingSince: d.at}
	if err := sweep.Housekeeping.AfterSweep(ctx, d.root, categoryID, outcome); err != nil {
		d.job.logger.Warn("scan housekeeping failed", slog.Int64("root_folder_id", d.root.ID), slog.Any("error", err))
	}
}
