package music

import (
	"context"
	"log/slog"

	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
)

// videoRead is what a video's match read of it, for the step after it is recorded: the artist its name or tags give and
// the video recording or live album a lookup named, nil when none did.
type videoRead struct {
	Artist   string
	Identity *VideoIdentity
}

// matchVideoUnit matches a music library's video file in place: one work named by the file itself, or by the video
// recording or live album MusicBrainz names for it, until a lookup or a person names it (D6 for video).
func (m Matcher) matchVideoUnit(ctx context.Context, request batch.MatchRequest, unit inspect.Unit) batch.UnitMatch {
	kind := ""
	if m.kindOf != nil {
		kind = m.kindOf(request.CategoryID)
	}
	match := batch.UnitMatch{Files: make(map[string]batch.FileMatch, len(unit.Media))}
	for _, file := range unit.Media {
		claim := InspectVideo(file.RelPath, scannedProbe(request, file.RelPath), kind)
		identity, err := IdentifyVideo(ctx, m.videos, claim, m.chainConfig().AmbiguityThreshold)
		if err != nil {
			m.logger.Warn("video lookup failed; left unverified", slog.String("path", file.RelPath), slog.Any("error", err))
		}
		link := videoLink(claim, identity, localVideoKey(request.SourcePath, file.RelPath), 0, 0)
		external := model.ExternalID{Provider: link.Provider, ExternalID: link.ExternalID, Confidence: link.Confidence}
		m.videoReads.Keep(external, videoRead{Artist: claim.Artist, Identity: identity})
		match.Files[file.RelPath] = batch.FileMatch{Work: &batch.FileWork{External: external, Work: link.Work, Lead: claim.Artist}}
	}
	return match
}
