package app

import (
	"context"
	"path"
	"strings"

	"github.com/makearr/Solarr/internal/acquiring/judge"
	"github.com/makearr/Solarr/internal/acquiring/releasefacts"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// importQuality is the profile a download's file fits, by what the probe measures of it; where nothing can be measured
// the judgement made of the release when it was grabbed stands.
func (p *process) importQuality(ctx context.Context, acquisitionID, categoryID int64, file string) int64 {
	acquisitions := library.NewAcquisitions(p.library)
	grabbed, err := acquisitions.QualityProfileOf(ctx, acquisitionID)
	if err != nil {
		p.logger.Warn("import: the grabbed quality was not read", "acquisition_id", acquisitionID, "error", err)
	}
	acquisition, err := acquisitions.Get(ctx, acquisitionID)
	if err != nil || acquisition.DesiredItemID == nil {
		return grabbed
	}
	measured, ok := p.probeMeasured(ctx, file)
	if !ok || measured.AudioCodec == "" && measured.VideoCodec == "" {
		return grabbed
	}
	profiles, err := judge.LibraryProfiles(ctx, library.NewDesired(p.library), p.cache.Snapshot(), *acquisition.DesiredItemID, categoryID)
	if err != nil {
		p.logger.Warn("import: the quality was not judged", "acquisition_id", acquisitionID, "error", err)
		return grabbed
	}
	facts := releasefacts.Arrived(measured, file, acquisition.CandidateTitle)
	facts.File.Extension = strings.TrimPrefix(strings.ToLower(path.Ext(file)), ".")
	facts.File.Lossless = mediatool.LosslessCodec(measured.AudioCodec)
	facts.File.OverallBitrate = measured.OverallBitrate
	for _, component := range judge.EvaluateInOrder(profiles, facts, nil).Components {
		if component.ProfileID != 0 {
			return component.ProfileID
		}
	}
	// A file every profile refuses fits none of them; a library that only has a target judges none.
	if len(profiles) > 0 && profiles[0].ID != 0 {
		return model.QualityProfileNone
	}
	return 0
}
