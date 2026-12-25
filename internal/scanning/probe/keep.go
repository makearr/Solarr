package probe

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"path"
	"slices"

	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// Keep records what a scan's own probe measured of the files it registered, by their path in the root, so the sweep
// does not read each of them a second time. With end verification on, the files are left to the sweep, which does both.
func (j *Job) Keep(ctx context.Context, rootFolderID int64, probes map[string]mediatool.Probe) error {
	if len(probes) == 0 || (j.verifying != nil && j.verifying()) {
		return nil
	}
	root := j.rootPath(rootFolderID)
	if root == "" {
		return fmt.Errorf("probe: root folder %d is not configured", rootFolderID)
	}
	files, err := j.physical.UnmeasuredAt(ctx, rootFolderID, slices.Sorted(maps.Keys(probes)))
	if err != nil {
		return err
	}
	folders := folderListings{fsys: j.fs}
	for _, file := range files {
		if err := j.record(ctx, file, path.Join(root, file.RelPath), probes[file.RelPath], &folders, nil); err != nil {
			// The sweep takes up what is left unmeasured.
			j.logger.WarnContext(ctx, "keeping a scan's probe failed", slog.Int64("media_object_id", file.MediaObjectID), slog.Any("error", err))
		}
	}
	return nil
}
