package comic

import (
	"context"
	"fmt"
	"path"
	"slices"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/learned"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// Files is the type's media.PlacingFiles: a queued file becomes a file of the series a person names, on the parts its
// name or metadata gives; with the series' folder when asked.
type Files struct {
	Resolver     Resolver
	FS           fsx.FS
	Unidentified library.Unidentified
	Physical     library.Physical
	Clock        clock.Clock
	// Identity lets the files leave the unverified series they were kept on; nil leaves them there.
	Identity *library.Identity
	// RootPath is the path of a root folder; false when it is unknown.
	RootPath func(rootFolderID int64) (string, bool)
	// AllowAgain lifts the exclusion of a series a person names on purpose; nil lifts nothing.
	AllowAgain func(ctx context.Context, provider, externalID string) error
	Recall     batch.Recall
	// Numbering keeps how a series' files number their issues; nil keeps nothing.
	Numbering func(ctx context.Context, rule learned.Rule)
}

var _ media.PlacingFiles = Files{}

// PlaceFile implements media.PlacingFiles.
func (f Files) PlaceFile(ctx context.Context, categoryID, mediaObjectID int64, placement media.Placement, wholeFolder bool) (int64, int64, error) {
	if !f.Resolver.Service.namesSeries(placement.Provider) {
		return 0, 0, fmt.Errorf("%w: %s %q is not a comic provider id", media.ErrInvalidAdd, placement.Provider, placement.ExternalID)
	}
	if f.AllowAgain != nil {
		if err := f.AllowAgain(ctx, placement.Provider, placement.ExternalID); err != nil {
			return 0, 0, err
		}
	}
	workID := f.Resolver.ByIDs(ctx, categoryID, map[string]string{placement.Provider: placement.ExternalID})
	if workID <= 0 {
		return 0, 0, fmt.Errorf("%w: that series could not be added", media.ErrInvalidAdd)
	}
	entry, err := f.Unidentified.Get(ctx, mediaObjectID)
	if err != nil {
		return 0, 0, err
	}
	files := []int64{mediaObjectID}
	if wholeFolder {
		if files, err = f.Unidentified.InFolder(ctx, entry.RootFolderID, entry.RelPath); err != nil {
			return 0, 0, err
		}
		// The named file first: the number typed for it is what the files beside it are then read by.
		files = append([]int64{mediaObjectID}, slices.DeleteFunc(files, func(id int64) bool { return id == mediaObjectID })...)
	}
	now := f.Clock.Now()
	manga := isMangaKind(f.Resolver.Service.kind(categoryID))
	var placed int64
	for _, id := range files {
		waiting, err := f.Unidentified.Get(ctx, id)
		if err != nil {
			return workID, placed, err
		}
		facts, _ := Probe(ctx, f.FS, path.Join(f.rootPathOf(waiting.RootFolderID), waiting.RelPath))
		keys := PartKeys(claimsOfPath(waiting.RelPath, facts), manga)
		stated := id == mediaObjectID && len(placement.Parts) > 0
		if stated {
			keys = statedKeys(keys, placement.Parts, manga)
		} else {
			keys = taughtKeys(ctx, f.Recall, categoryID, workID, waiting.RelPath, manga, keys)
		}
		if len(keys) == 0 {
			keys = f.Resolver.Service.collectedParts(ctx, categoryID, workID, claimsOfPath(waiting.RelPath, facts))
		}
		if len(keys) == 0 && len(files) == 1 {
			keys = f.Resolver.Service.onlyPart(ctx, workID)
		}
		if len(keys) == 0 {
			continue
		}
		f.Resolver.Service.EnsureParts(ctx, categoryID, workID, keys)
		result, err := f.Resolver.Service.Series.AttachFiles(ctx, now, workID, waiting.RootFolderID, []library.SeriesFileLink{{MediaObjectID: id, Parts: keys}})
		if err != nil {
			return workID, placed, err
		}
		if len(result.Unresolved) > 0 {
			continue
		}
		recordPageFacts(ctx, f.Physical, id, path.Ext(waiting.RelPath), facts, now.Unix())
		if err := f.Unidentified.RecordManual(ctx, id, workID, now.Unix()); err != nil {
			return workID, placed, err
		}
		if err := f.Unidentified.Clear(ctx, []int64{id}); err != nil {
			return workID, placed, err
		}
		placed++
		if stated && f.Numbering != nil {
			if rule, ok := NumberingRule(waiting.RelPath, manga, placement.Parts[0]); ok {
				rule.CategoryID, rule.WorkID = &categoryID, workID
				f.Numbering(ctx, rule)
			}
		}
		if f.Identity != nil {
			if present, err := f.Identity.AnyUnverified(ctx); err != nil {
				return workID, placed, err
			} else if present {
				if _, err := f.Identity.LeaveUnverified(ctx, []int64{id}); err != nil {
					return workID, placed, err
				}
			}
		}
	}
	if placed == 0 {
		return workID, 0, fmt.Errorf("%w: no issue, volume or chapter number could be read from the file", media.ErrInvalidAdd)
	}
	return workID, placed, nil
}

func (f Files) rootPathOf(rootFolderID int64) string {
	root, _ := f.RootPath(rootFolderID)
	return root
}
