package scan

import (
	"context"
	"log/slog"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
)

func stampOf(file Found) library.PathStamp {
	return library.PathStamp{RelPath: file.RelPath, SizeBytes: file.SizeBytes, MtimeNs: file.ModTime.UnixNano()}
}

// withoutSettled takes out of a batch the files nothing is left to learn from: those a person holds out of identification and, in a full rescan, those unchanged since they were measured and attached. They are noted as seen so the missing sweep leaves them.
func (j *Job) withoutSettled(ctx context.Context, root settings.RootFolder, batch Batch, skipUnchanged bool) (Batch, error) {
	if len(batch.Files) == 0 {
		return batch, nil
	}
	relPaths := make([]string, len(batch.Files))
	stamps := make([]library.PathStamp, len(batch.Files))
	for index, file := range batch.Files {
		relPaths[index], stamps[index] = file.RelPath, stampOf(file)
	}
	held, err := j.physical.HeldPaths(ctx, root.ID, relPaths)
	if err != nil {
		return batch, err
	}
	var unchanged map[string]bool
	if skipUnchanged {
		if unchanged, err = j.physical.UnchangedAttached(ctx, root.ID, stamps); err != nil {
			return batch, err
		}
	}
	if len(held) == 0 && len(unchanged) == 0 {
		return batch, nil
	}
	var kept []Found
	var settled []string
	for _, file := range batch.Files {
		if held[file.RelPath] || unchanged[file.RelPath] {
			settled = append(settled, file.RelPath)
			continue
		}
		kept = append(kept, file)
	}
	if err := j.physical.NoteSeen(ctx, root.ID, settled, j.clock.Now().Unix()); err != nil {
		return batch, err
	}
	batch.Files = kept
	return batch, nil
}

// rememberMtimes keeps what the batch's files looked like, so the next full rescan can tell them unchanged.
func (j *Job) rememberMtimes(ctx context.Context, root settings.RootFolder, files []Found) {
	stamps := make([]library.PathStamp, len(files))
	for index, file := range files {
		stamps[index] = stampOf(file)
	}
	if err := j.physical.RecordMtimes(ctx, root.ID, stamps); err != nil {
		j.logger.Warn("scan modification times not kept", slog.Int64("root_folder_id", root.ID), slog.Any("error", err))
	}
}
