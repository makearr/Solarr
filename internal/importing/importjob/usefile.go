package importjob

import (
	"context"
	"fmt"

	"github.com/makearr/Solarr/internal/db/library"
	importbatch "github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
)

// UseFile names the one track a single chosen file is to be placed as.
type UseFile struct {
	Provider   string `json:"provider"`
	ExternalID string `json:"external_id"`
	ReleaseID  string `json:"release_id"`
	Disc       int    `json:"disc"`
	Track      int    `json:"track"`
	// WorkID and PartID are the track that was asked for, checked again before placing.
	WorkID int64 `json:"work_id"`
	PartID int64 `json:"part_id"`
}

// FilePreview is a chosen file beside an album: what it is, which track it looks like, and where a copy would go.
type FilePreview struct {
	Pairing importbatch.Pairing
	Planned string
}

// PreviewFile reads one file as if paired with a track of the named album, without recording or placing anything. A
// zero disc and track asks only what the file is.
func (m ManualCommitter) PreviewFile(
	ctx context.Context, categoryID int64, file string, use UseFile,
) (FilePreview, error) {
	importer := m.importerFor(categoryID)
	pairer, pairs := importer.(importbatch.Pairer)
	planner, plans := importer.(importbatch.Planner)
	if !pairs || !plans {
		return FilePreview{}, fmt.Errorf("importjob: library %d: %w", categoryID, ErrHeldCommitNotBuilt)
	}
	floor, books := typeWalk(importer)
	root, own := unitsRoot(m.fsys, file)
	var units []inspect.Unit
	if _, err := inspect.NewWalker().Walk(ctx, m.fsys, root, inspect.WalkState{}, inspect.WalkOptions{
		MediaSizeFloorBytes: floor, Books: books, Only: onlyThese(own),
	}, func(_ context.Context, cluster []inspect.Unit) error {
		units = append(units, cluster...)
		return nil
	}); err != nil {
		return FilePreview{}, fmt.Errorf("importjob: read %s: %w", file, err)
	}
	if own == nil || len(units) != 1 || len(units[0].Media) != 1 {
		return FilePreview{}, fmt.Errorf("importjob: %s: %w", file, ErrNotOneFile)
	}
	request := importbatch.HeldRequest{CategoryID: categoryID, SourcePath: root, Loose: true, Unit: units[0], ReleaseID: use.ReleaseID,
		As: &importbatch.Named{Provider: use.Provider, ExternalID: use.ExternalID}}
	pairing, err := pairer.Pairing(ctx, request, true)
	if err != nil {
		return FilePreview{}, err
	}
	preview := FilePreview{Pairing: pairing}
	if use.Track == 0 {
		return preview, nil
	}
	request.ReleaseID, request.Pairs = pairing.ReleaseID, []importbatch.Pair{{RelPath: units[0].Media[0].RelPath, Disc: use.Disc, Track: use.Track}}
	if preview.Planned, err = planner.PlannedPath(ctx, request); err != nil {
		return FilePreview{}, err
	}
	return preview, nil
}

// ErrNotOneFile is a choice that is not a single media file.
var ErrNotOneFile = fmt.Errorf("importjob: not a single media file")

// PlaceFile places the file a session was opened for on its track, on the word of the person who chose it.
func (m ManualCommitter) PlaceFile(ctx context.Context, sessionID int64, use UseFile) error {
	units, err := m.sessions.ListUnits(ctx, sessionID)
	if err != nil {
		return fmt.Errorf("importjob: units of session %d: %w", sessionID, err)
	}
	for _, unit := range units {
		if unit.Decision != library.UnitQueue {
			continue
		}
		session, held, err := m.heldUnit(ctx, unit.ID)
		if err != nil {
			return err
		}
		reconstructed, err := m.rewalk(ctx, session, held, m.importerFor(*held.PlacesInto(session)))
		if err != nil {
			return err
		}
		if len(reconstructed.Media) != 1 {
			return fmt.Errorf("importjob: unit %d: %w", unit.ID, ErrNotOneFile)
		}
		named := importbatch.Named{Provider: use.Provider, ExternalID: use.ExternalID}
		_, err = m.placeHeld(ctx, session, held, &named, pairedOn{
			named: named, releaseID: use.ReleaseID, copyOnly: true,
			pairs: []importbatch.Pair{{RelPath: reconstructed.Media[0].RelPath, Disc: use.Disc, Track: use.Track}},
		})
		return err
	}
	return fmt.Errorf("importjob: session %d holds no unit to place: %w", sessionID, ErrNotOneFile)
}
