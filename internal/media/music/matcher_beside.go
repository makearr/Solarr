package music

import (
	"context"
	"maps"
	"slices"

	"github.com/makearr/Solarr/internal/identify/learned"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/importing/batch"
)

// PassBeside places a folder on the candidate whose artist the albums beside it are by.
const PassBeside = "beside"

// besideAlbums is, per held unit, the release group the recognised neighbouring folders tip over the threshold.
func besideAlbums(request batch.MatchRequest, matches []batch.UnitMatch, floor float64) map[int]model.ExternalID {
	artists := map[string]map[string]bool{}
	for index, found := range matches {
		for relPath, file := range found.Files {
			if !placedOnAWork(file) {
				continue
			}
			artist := request.Scanned[relPath].Probe.Tags.First("albumartist", "album_artist", "artist")
			for _, folder := range batch.Neighbourhoods(request.Units[index]) {
				if artists[folder] == nil {
					artists[folder] = map[string]bool{}
				}
				artists[folder][learned.NameKey(artist)] = true
			}
		}
	}
	tipped := map[int]model.ExternalID{}
	for index, found := range matches {
		if len(found.Candidates) == 0 || slices.ContainsFunc(slices.Collect(maps.Values(found.Files)), placedOnAWork) {
			continue
		}
		ties := make([]learned.Tie, len(found.Candidates))
		for at, candidate := range found.Candidates {
			credit := learned.NameKey(factOf(candidate, EvidenceArtist))
			ties[at].Maker = credit != "" && slices.ContainsFunc(batch.Neighbourhoods(request.Units[index]), func(folder string) bool { return artists[folder][credit] })
		}
		found.Files = nil
		if best := batch.Beside(found, ties, floor).External; best != nil && best.Provider == ProviderReleaseGroup {
			tipped[index] = *best
		}
	}
	return tipped
}

// placedOnAWork says a provider's work holds the file, not the folder's own unverified one.
func placedOnAWork(file batch.FileMatch) bool {
	return !file.Unplaced && file.Work != nil && !file.Work.External.Local()
}

func factOf(candidate model.Identification, kind string) string {
	for _, fact := range candidate.Evidence {
		if fact.Kind == kind {
			return fact.Detail
		}
	}
	return ""
}

// settleBeside reads the tipped units' files again with the release group their neighbours point at.
func (m Matcher) settleBeside(ctx context.Context, request batch.MatchRequest, asked []inPlaceRequest, matches []batch.UnitMatch) {
	for index, external := range besideAlbums(request, matches, request.Floor(m.threshold)()) {
		again := asked[index]
		again.beside = &external
		matches[index] = withoutRefused(m.matchInPlace(ctx, again).unitMatch(), m.Recall.Matching(ctx, request, request.Units[index]))
	}
}
