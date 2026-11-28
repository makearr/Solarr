package scan

import (
	"context"
	"log/slog"

	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// Measurements keeps what a scan's probe measured of the files its consumer registered; *probe.Job is one.
type Measurements interface {
	Keep(ctx context.Context, rootFolderID int64, probes map[string]mediatool.Probe) error
}

func (j *Job) keepProbes(ctx context.Context, rootFolderID int64, observed []Observed) {
	probes := map[string]mediatool.Probe{}
	for _, one := range observed {
		// A file no probe was asked for has a zero Probe, with no path.
		if one.Probe.Path != "" && one.Probe.Err == nil {
			probes[one.File.RelPath] = one.Probe
		}
	}
	if err := j.measurements.Keep(ctx, rootFolderID, probes); err != nil {
		j.logger.Warn("a scan's probe results not kept; the probe sweep reads the files again", slog.Any("error", err))
	}
}
