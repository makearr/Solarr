package works

import (
	"context"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/importing/batch"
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
