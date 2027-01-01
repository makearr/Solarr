package review

import (
	"context"
	"fmt"
	"path"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/scanning/scan"
)

// ScreenHold keeps the files another type claimed out of a library: registered as files, waiting in Review with the reason.
type ScreenHold struct {
	FS           fsx.FS
	Physical     library.Physical
	Unidentified library.Unidentified
	Clock        clock.Clock
}

// Identified answers which of the root's files a provider id already names.
func (h ScreenHold) Identified(ctx context.Context, root settings.RootFolder, files []scan.Observed) (map[string]bool, error) {
	relPaths := make([]string, len(files))
	for i, observed := range files {
		relPaths[i] = observed.File.RelPath
	}
	return h.Physical.IdentifiedPaths(ctx, root.ID, relPaths)
}

// Hold registers the files and queues each with its reason.
func (h ScreenHold) Hold(ctx context.Context, root settings.RootFolder, files []scan.Observed, reasons []string) error {
	now := h.Clock.Now()
	physical := make([]library.PhysicalFile, 0, len(files))
	kept := make([]int, 0, len(files))
	for i, observed := range files {
		quick, oshash, err := library.Hashes(h.FS, path.Join(root.Path, observed.File.RelPath), observed.File.SizeBytes, true)
		if library.FileVanished(err) {
			continue
		}
		if err != nil {
			return fmt.Errorf("screen hold: %w", err)
		}
		physical = append(physical, library.PhysicalFile{RelPath: observed.File.RelPath, SizeBytes: observed.File.SizeBytes, QuickHash: quick, OSHash: oshash, FirstSeenAt: now})
		kept = append(kept, i)
	}
	if len(physical) == 0 {
		return nil
	}
	registered, err := h.Physical.RegisterBatch(ctx, root.ID, physical)
	if err != nil {
		return fmt.Errorf("screen hold: %w", err)
	}
	entries := make([]library.QueueEntry, len(registered))
	for n, one := range registered {
		claim := model.Identification{
			Strategy: "screen", Precedence: model.PrecedenceInferred, Confidence: 0.1,
			Evidence: []model.MatchEvidence{{Kind: "parse", Detail: "held for review: " + reasons[kept[n]]}},
		}
		entries[n] = library.QueueEntry{
			MediaObjectID: one.MediaObjectID, RootFolderID: root.ID, RelPath: physical[n].RelPath,
			Candidates: []model.Identification{claim}, At: now.Unix(),
		}
	}
	return h.Unidentified.Record(ctx, entries)
}
