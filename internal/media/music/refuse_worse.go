package music

import (
	"context"
	"path"
	"strings"

	"github.com/makearr/Solarr/internal/acquiring/judge"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/parse"
	"github.com/makearr/Solarr/internal/identify/score"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// judgedUnit is a unit after its files were judged against the album's owned tracks: the files to place, which of
// them land on a track the album already holds, and why the others were refused.
type judgedUnit struct {
	unit       inspect.Unit
	replacing  map[string]bool
	rejections []model.Rejection
}

// refuseWorse leaves out, before anything is placed, each file that does not strictly beat the owned file of its track
// (a tie keeps the owned one); the cutoff check after the import recycles what a winner replaced.
func (c Committer) refuseWorse(
	ctx context.Context, unit inspect.Unit, best model.Identification, tags Resolved, categoryID int64, matched *AlbumPlacement, releaseTitle string,
) (judgedUnit, error) {
	judged := judgedUnit{unit: unit}
	if c.snapshot == nil || c.desired == nil {
		return judged, nil
	}
	workID, found, err := c.identity.WorkByExternalID(ctx, best.ExternalID.Provider, best.ExternalID.ExternalID)
	if err != nil || !found {
		return judged, err
	}
	itemID, err := c.albumItemOf(ctx, workID, categoryID)
	if err != nil || itemID == 0 {
		return judged, err
	}
	owned, err := c.desired.MeasuredFiles(ctx, workID)
	if err != nil || len(owned) == 0 {
		return judged, err
	}
	heldOn := map[string][]library.MeasuredFile{}
	for _, file := range owned {
		heldOn[file.MediaRef] = append(heldOn[file.MediaRef], file)
	}
	tracks, err := c.tracksOf(ctx, workID, unit, tags, matched)
	if err != nil {
		return judged, err
	}
	judged.replacing = map[string]bool{}
	refused := map[string]bool{}
	for _, media := range unit.Media {
		held := heldOn[tracks[media.RelPath]]
		if len(held) == 0 {
			continue
		}
		judged.replacing[media.RelPath] = true
		measured, ok := tags.MeasuredFor(model.FileRef{RelPath: media.RelPath})
		if !ok {
			continue
		}
		rejection, err := c.refuseAgainst(ctx, itemID, categoryID, arrivedFacts(measured, media.RelPath, releaseTitle, tags.LossyOrigin[media.RelPath]), held)
		if err != nil {
			return judged, err
		}
		if rejection != nil {
			refused[media.RelPath] = true
			judged.rejections = append(judged.rejections, *rejection)
		}
	}
	if len(refused) == 0 {
		return judged, nil
	}
	judged.unit = withoutFiles(unit, refused)
	return judged, nil
}

// refuseAgainst is the rejection of an arrived file that beats none of the measured files held on its track; nil when
// it beats one, when none is measured or when no profile judges.
func (c Committer) refuseAgainst(ctx context.Context, itemID, categoryID int64, arrived score.Facts, held []library.MeasuredFile) (*model.Rejection, error) {
	var refusal *model.Rejection
	for _, file := range held {
		if !file.Measured {
			continue
		}
		rejection, err := judge.RefuseWorse(ctx, *c.desired, c.snapshot(), itemID, categoryID, file.MediaObjectID, arrived, measuredFacts(file))
		if err != nil || rejection == nil {
			return nil, err
		}
		refusal = rejection
	}
	return refusal, nil
}

// albumItemOf is the album item a library holds for the work, 0 when it holds none.
func (c Committer) albumItemOf(ctx context.Context, workID, categoryID int64) (int64, error) {
	items, err := c.desired.AlbumItemsForWork(ctx, workID)
	if err != nil {
		return 0, err
	}
	for _, item := range items {
		if item.CategoryID == categoryID {
			return item.ID, nil
		}
	}
	return 0, nil
}

// tracksOf is the track (media ref) each file of the unit lands on, aligned to the work's tracklist as a placed file is.
func (c Committer) tracksOf(ctx context.Context, workID int64, unit inspect.Unit, tags Resolved, matched *AlbumPlacement) (map[string]string, error) {
	allParts, err := c.desired.AllParts(ctx, workID)
	if err != nil || len(allParts) == 0 {
		return nil, err
	}
	recordingMBIDs, err := c.desired.ExternalIDsFor(ctx, allParts, ProviderRecording)
	if err != nil {
		return nil, err
	}
	parts := make([]Part, len(allParts))
	for index, part := range allParts {
		parts[index] = Part{PartID: part.ID, MediaRef: part.MediaRef, Title: part.Title.String, RecordingMBID: recordingMBIDs[part.ID]}
	}
	candidates := make([]TrackFile, 0, len(unit.Media))
	for _, media := range unit.Media {
		fileTags, err := tags.TagsFor(ctx, model.FileRef{RelPath: media.RelPath})
		if err != nil {
			continue
		}
		track, _ := matched.trackOf(media.RelPath, fileTags)
		track.RelPath = media.RelPath
		candidates = append(candidates, track)
	}
	tracks := make(map[string]string, len(candidates))
	for _, aligned := range Align(parts, candidates).Parts {
		if aligned.File != nil {
			tracks[aligned.File.RelPath] = aligned.Part.MediaRef
		}
	}
	return tracks, nil
}

// withoutFiles is the unit without the refused media, and without the extra files named like one of them (its lyrics).
func withoutFiles(unit inspect.Unit, refused map[string]bool) inspect.Unit {
	kept := unit
	kept.Media = nil
	refusedStems := map[string]bool{}
	for _, media := range unit.Media {
		if refused[media.RelPath] {
			refusedStems[pathStem(media.RelPath)] = true
			continue
		}
		kept.Media = append(kept.Media, media)
	}
	kept.Other = nil
	for _, other := range unit.Other {
		if !refusedStems[pathStem(other.RelPath)] {
			kept.Other = append(kept.Other, other)
		}
	}
	return kept
}

// arrivedFacts is what the probe measured of a file not yet placed, in the form the cutoff check reads a placed one,
// so the two are compared on the same rounding; releaseTitle is what its download was named, empty for an unnamed folder.
func arrivedFacts(measured mediatool.Measured, relPath, releaseTitle string, lossyOrigin []model.BandLevel) score.Facts {
	bitrate := measured.OverallBitrate
	if bitrate <= 0 {
		bitrate = measured.AudioBitrate
	}
	release := parse.Parse(releaseTitle).Attributes
	facts := measuredFacts(library.MeasuredFile{
		Measured: true, AudioCodec: measured.AudioCodec, Extension: strings.TrimPrefix(strings.ToLower(path.Ext(relPath)), "."),
		BitrateKbps: bitrate / 1000, Lossless: mediatool.LosslessCodec(measured.AudioCodec),
		AudioLanguages: measured.AudioLanguages, LyricsLanguages: measured.LyricsLanguages,
		ReleaseTitle: releaseTitle, ReleaseSource: release.Source, ReleaseGroup: release.ReleaseGroup, LossyOrigin: lossyOrigin,
	})
	facts.File.ProperRepack = release.ProperRepack
	return facts
}
