package scan

import (
	"context"
	"log/slog"
	"path"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
)

// Waiting is the identification queue a file ffprobe cannot read joins, so it is listed and asked about again with the queue's own back-off.
type Waiting interface {
	Record(ctx context.Context, entries []library.QueueEntry) error
}

// recordUnreadable registers the files of a batch ffprobe could not read and queues them; no consumer takes a file it cannot read, and an incremental scan never revisits an unchanged folder.
func (j *Job) recordUnreadable(ctx context.Context, root settings.RootFolder, observed []Observed) {
	if j.waiting == nil {
		return
	}
	var files []library.PhysicalFile
	now := j.clock.Now()
	for _, one := range observed {
		if one.Probe.Err == nil {
			continue
		}
		hash, _, err := library.Hashes(j.fsys, path.Join(root.Path, one.File.RelPath), one.File.SizeBytes, false)
		if err != nil {
			// A vanished or unreadable-at-the-byte-level file cannot be registered; the next scan sees it again.
			j.logger.Debug("unprobeable file not registered", slog.String("path", one.File.RelPath), slog.Any("error", err))
			continue
		}
		files = append(files, library.PhysicalFile{RelPath: one.File.RelPath, SizeBytes: one.File.SizeBytes, QuickHash: hash, FirstSeenAt: now})
	}
	if len(files) == 0 {
		return
	}
	registered, err := j.physical.RegisterBatch(ctx, root.ID, files)
	if err != nil {
		j.logger.Warn("unreadable files not registered", slog.Int64("root_folder_id", root.ID), slog.Any("error", err))
		return
	}
	entries := make([]library.QueueEntry, len(files))
	for index, file := range files {
		entries[index] = library.QueueEntry{MediaObjectID: registered[index].MediaObjectID, RootFolderID: root.ID, RelPath: file.RelPath, At: now.Unix()}
	}
	if err := j.waiting.Record(ctx, entries); err != nil {
		j.logger.Warn("unreadable files not queued", slog.Int64("root_folder_id", root.ID), slog.Any("error", err))
	}
}
