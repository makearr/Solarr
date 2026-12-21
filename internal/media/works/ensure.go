package works

import (
	"context"
	"fmt"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// ensureChunk bounds the files one write finds or creates the works of.
const ensureChunk = 200

// Ensure is ENSURE (plan/09 section 11): the works files were identified as, found or created as stubs and the files
// linked to them. Enrichment fills a new work in later, so no source is asked inside the write.
type Ensure struct {
	Identity library.Identity
	Clock    clock.Clock
}

// EnsureFile is one file and the work it is.
type EnsureFile struct {
	MediaObjectID, RootFolderID int64
	Work                        batch.FileWork
}

// Files finds or creates each file's work, links the file to it and answers, parallel to files, which work and whether
// this call created it: a revert removes only what an import created.
func (e Ensure) Files(ctx context.Context, files []EnsureFile) ([]library.WorkResolution, error) {
	resolutions := make([]library.WorkResolution, 0, len(files))
	for start := 0; start < len(files); start += ensureChunk {
		chunk := files[start:min(start+ensureChunk, len(files))]
		links := make([]library.WorkLink, len(chunk))
		for i, file := range chunk {
			links[i] = library.WorkLink{
				Provider: file.Work.External.Provider, ExternalID: file.Work.External.ExternalID,
				Confidence: file.Work.External.Confidence, Work: file.Work.Work, Edition: file.Work.Edition,
				RootFolderID: file.RootFolderID, MediaObjectID: file.MediaObjectID,
			}
		}
		resolved, err := e.Identity.ResolveWorksDetailed(ctx, e.Clock.Now(), links)
		if err != nil {
			return nil, err
		}
		resolutions = append(resolutions, resolved...)
	}
	return resolutions, nil
}

// Promoted is an unverified work whose files moved onto the work they turned out to be.
type Promoted struct {
	library.WorkResolution
	MediaObjectIDs []int64
	RootFolderID   int64
}

// ErrNothingToPromote is an unverified work that holds no files to move.
var ErrNothingToPromote = media.Refusal("works: the unverified work holds no files")

// Promote is "Identify as..." on an unverified work, for every type: its files are linked to the work external names (the
// work's own name carried over unless the library already knows the work), then the unverified work is released. The
// files stay where they are; the type's own work after it (wanting, parts) is the caller's.
func (e Ensure) Promote(ctx context.Context, fromWorkID int64, external model.ExternalID) (Promoted, error) {
	work, err := e.Identity.WorkIdentityOf(ctx, fromWorkID)
	if err != nil {
		return Promoted{}, err
	}
	if known, found, err := e.Identity.KnownWork(ctx, external.Provider, external.ExternalID); err != nil {
		return Promoted{}, fmt.Errorf("works: promote work %d: %w", fromWorkID, err)
	} else if found {
		work.CanonicalTitle, work.SortTitle = known.Title, library.SortTitle(known.Title)
	}
	locations, err := e.Identity.WorkFileRoots(ctx, fromWorkID)
	if err != nil {
		return Promoted{}, err
	}
	if len(locations) == 0 {
		return Promoted{}, fmt.Errorf("works: promote work %d: %w", fromWorkID, ErrNothingToPromote)
	}
	files := make([]EnsureFile, len(locations))
	mediaObjectIDs := make([]int64, len(locations))
	for index, location := range locations {
		mediaObjectIDs[index] = location.MediaObjectID
		files[index] = EnsureFile{MediaObjectID: location.MediaObjectID, RootFolderID: location.RootFolderID, Work: batch.FileWork{External: external, Work: work}}
	}
	// Linked to the chosen work first, so a failure never leaves the files belonging to nothing.
	resolutions, err := e.Files(ctx, files)
	if err != nil {
		return Promoted{}, fmt.Errorf("works: promote work %d: %w", fromWorkID, err)
	}
	if _, err := e.Identity.ReleaseWork(ctx, fromWorkID); err != nil {
		return Promoted{}, err
	}
	return Promoted{WorkResolution: resolutions[0], MediaObjectIDs: mediaObjectIDs, RootFolderID: locations[0].RootFolderID}, nil
}
