package importjob

import (
	"context"

	"github.com/makearr/Solarr/internal/db/library"
	importbatch "github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// releaseNotes reads what a grabbed release said about itself, so the import keeps it with the files it brought (QUAL-1).
// The zero value records nothing.
type releaseNotes struct {
	acquisitions importbatch.AcquisitionSource
	clock        clock.Clock
}

// originOf is what to keep for the files an importer placed from a download, or from a folder that is named like a
// release; nil when the media type cannot read release names or the name says nothing.
func (n releaseNotes) originOf(ctx context.Context, importer importbatch.Importer, acquisitionID *int64, name string) *library.ReleaseOrigin {
	reader, ok := importer.(importbatch.ReleaseReader)
	if !ok || n.clock == nil {
		return nil
	}
	origin := library.ReleaseOrigin{Title: name, GrabbedAt: n.clock.Now().Unix()}
	if acquisitionID != nil {
		if n.acquisitions == nil {
			return nil
		}
		acquisition, err := n.acquisitions.Get(ctx, *acquisitionID)
		if err != nil || acquisition.CandidateTitle == "" {
			return nil
		}
		origin.Title, origin.IndexerID, origin.GrabbedAt = acquisition.CandidateTitle, acquisition.IndexerID, acquisition.CreatedAt
	}
	facts, ok := reader.ReleaseFactsOf(origin.Title)
	if !ok {
		return nil
	}
	origin.Source, origin.Group, origin.Revision = facts.Source, facts.Group, facts.Revision
	return &origin
}

// titleOf is the release name a download was grabbed as; empty for a folder a person pointed at or a grab that is gone.
func (n releaseNotes) titleOf(ctx context.Context, acquisitionID *int64) string {
	if acquisitionID == nil || n.acquisitions == nil {
		return ""
	}
	acquisition, err := n.acquisitions.Get(ctx, *acquisitionID)
	if err != nil {
		return ""
	}
	return acquisition.CandidateTitle
}
