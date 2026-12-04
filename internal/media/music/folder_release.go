package music

import (
	"context"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/identify/match"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/parse"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
	"github.com/makearr/Solarr/internal/platform/filekind"
)

const (
	// folderReleaseNamePenalty is how far the folder's artist and album may be from a release group's to count as naming it.
	folderReleaseNamePenalty = 0.2
	// folderReleaseSearchLimit and folderReleaseGroupsRead bound the lookups one folder costs: one search, a few tracklists.
	folderReleaseSearchLimit = 5
	folderReleaseGroupsRead  = 3
)

// FolderRelease is the release group a folder's own name ("Artist - Album (Year)") names, confirmed by MusicBrainz
// holding a release of it with about as many tracks as the folder has files; "" when nothing confirms it.
func FolderRelease(ctx context.Context, lookup AlbumLookup, folder string, files int) (string, error) {
	named, err := folderReleases(ctx, lookup, folder, files, 1)
	if err != nil || len(named) == 0 {
		return "", err
	}
	return named[0].MBID, nil
}

// folderReleases are up to want release groups the folder's name names, each confirmed as FolderRelease confirms one.
func folderReleases(ctx context.Context, lookup AlbumLookup, folder string, files, want int) ([]musicbrainz.ReleaseGroup, error) {
	named := parse.Parse(folder).Identity
	artist, album := strings.TrimSpace(named.Artist), strings.TrimSpace(named.Album)
	if artist == "" || album == "" || named.Discography || placeholderValues[strings.ToLower(artist)] {
		return nil, nil
	}
	matches, err := lookup.Search(ctx, musicbrainz.PriorityIdentify, artist, album, folderReleaseSearchLimit)
	if err != nil {
		return nil, fmt.Errorf("music: folder release %q: %w", folder, err)
	}
	var confirmed []musicbrainz.ReleaseGroup
	read := 0
	for _, group := range matches {
		if match.EditPenalty(album, group.Title) > folderReleaseNamePenalty ||
			min(artistPenalty(artist, group.ArtistCredit), artistPenalty(artist, group.ArtistNames)) > folderReleaseNamePenalty {
			continue
		}
		if read == folderReleaseGroupsRead || len(confirmed) == want {
			break
		}
		read++
		releases, err := lookup.Releases(ctx, musicbrainz.PriorityIdentify, group.MBID)
		if err != nil {
			return nil, fmt.Errorf("music: folder release %q: releases of %s: %w", folder, group.MBID, err)
		}
		if slices.ContainsFunc(releases, func(release musicbrainz.Release) bool { return trackCountClose(owedTracks(release), files) }) {
			confirmed = append(confirmed, group.ReleaseGroup)
		}
	}
	return confirmed, nil
}

// BreakTieByFolder settles a unit its chain left tied between release groups (an album and the compilation holding
// the same recordings) on the one the folder's name names, its year telling namesakes apart (an original and its
// reissue). It ranks below an untied match, and the result is unchanged when the folder does not tell them apart.
func BreakTieByFolder(
	ctx context.Context, lookup AlbumLookup, result model.ChainResult, folder string, files int, threshold float64,
) (model.ChainResult, error) {
	tied := tiedReleaseGroups(result.Candidates)
	if result.Best != nil || len(tied) < 2 || min(result.Candidates[tied[0]].Confidence, tieBreakConfidence) < threshold {
		return result, nil
	}
	named, err := folderReleases(ctx, lookup, folder, files, folderReleaseGroupsRead)
	if err != nil {
		return result, err
	}
	pick := onlyNamed(result.Candidates, tied, named)
	if year := parse.Parse(folder).Identity.Year; pick < 0 && year > 0 {
		pick = onlyNamed(result.Candidates, tied, slices.DeleteFunc(named, func(group musicbrainz.ReleaseGroup) bool {
			return yearOf(group.FirstReleaseDate) != year
		}))
	}
	if pick < 0 {
		return result, nil
	}
	best := result.Candidates[pick]
	best.Confidence = min(best.Confidence, tieBreakConfidence)
	id := *best.ExternalID
	id.Confidence = best.Confidence
	best.ExternalID = &id
	best.Evidence = append(slices.Clone(best.Evidence), model.MatchEvidence{Kind: EvidenceTieBreak, Detail: tieBreakFolderName})
	candidates := append([]model.Identification{best}, slices.Delete(slices.Clone(result.Candidates), pick, pick+1)...)
	return model.ChainResult{Best: &candidates[0], Candidates: candidates}, nil
}

// tieBreakFolderName is the tie_break evidence of a match the folder's name chose.
const tieBreakFolderName = "folder_name"

// tiedReleaseGroups are the indexes of the release groups ranked first together, none when a candidate of another kind leads.
func tiedReleaseGroups(candidates []model.Identification) []int {
	if len(candidates) == 0 {
		return nil
	}
	top := candidates[0]
	for _, candidate := range candidates[1:] {
		if candidate.Precedence > top.Precedence || candidate.Precedence == top.Precedence && candidate.Confidence > top.Confidence {
			top = candidate
		}
	}
	var tied []int
	for index, candidate := range candidates {
		if candidate.Precedence != top.Precedence || candidate.Confidence != top.Confidence {
			continue
		}
		if candidate.ExternalID == nil || candidate.ExternalID.Provider != ProviderReleaseGroup {
			return nil
		}
		tied = append(tied, index)
	}
	return tied
}

// onlyNamed is the one tied candidate among the named release groups, -1 when none or several are.
func onlyNamed(candidates []model.Identification, tied []int, named []musicbrainz.ReleaseGroup) int {
	pick := -1
	for _, index := range tied {
		if !slices.ContainsFunc(named, func(group musicbrainz.ReleaseGroup) bool {
			return group.MBID == candidates[index].ExternalID.ExternalID
		}) {
			continue
		}
		if pick >= 0 {
			return -1
		}
		pick = index
	}
	return pick
}

// trackCountClose allows a tenth of the folder, at least one track, for a bonus track or a missing hidden one.
func trackCountClose(tracks, files int) bool {
	return tracks > 0 && abs(tracks-files) <= max(1, files/10)
}

// owedTracks counts a release's tracks without its hidden pregaps.
func owedTracks(release musicbrainz.Release) int {
	count := 0
	for _, medium := range release.Media {
		for _, track := range medium.Tracks {
			if !track.Optional {
				count++
			}
		}
	}
	return count
}

// commonDirectory is the deepest folder holding every one of relPaths, "." for the inspected root itself.
func commonDirectory(relPaths []string) string {
	if len(relPaths) == 0 {
		return "."
	}
	dir := path.Dir(relPaths[0])
	for _, relPath := range relPaths[1:] {
		for dir != "." && relPath != dir && !strings.HasPrefix(relPath, dir+"/") {
			dir = path.Dir(dir)
		}
	}
	return dir
}

// unitPaths are the unit's media files, relative to the import's source.
func unitPaths(unit inspect.Unit) []string {
	relPaths := make([]string, len(unit.Media))
	for index, media := range unit.Media {
		relPaths[index] = media.RelPath
	}
	return relPaths
}

// wholeFolderGrouper keeps relPaths, the folder the grouper was built for, as one unit of releaseGroup however
// their tags split them; any other set asked about is grouped by tags alone.
func wholeFolderGrouper(tags inspect.TagGrouper, relPaths []string, releaseGroup string) inspect.TagGrouper {
	return func(asked []string) (inspect.TagGroups, bool) {
		if !slices.Equal(asked, relPaths) {
			return tags(asked)
		}
		all := make([]int, len(asked))
		for i := range all {
			all[i] = i
		}
		return inspect.TagGroups{
			Groups:  [][]int{all},
			Signals: []inspect.Signal{{Kind: inspect.SignalNamedRelease, Detail: releaseGroup}},
		}, true
	}
}

// splitAudioFolder says relPaths are all audio and their tags split them into more than one unit.
func splitAudioFolder(tags inspect.TagGrouper, relPaths []string) bool {
	for _, relPath := range relPaths {
		if filekind.Of(relPath) != filekind.Audio {
			return false
		}
	}
	grouped, ok := tags(relPaths)
	return ok && len(grouped.Groups) > 1
}

// NamedReleaseOf is the release group a unit's folder name was confirmed to name at inspection, "" for none.
func NamedReleaseOf(unit inspect.Unit) string {
	for _, signal := range unit.Evidence.Signals {
		if signal.Kind == inspect.SignalNamedRelease {
			return signal.Detail
		}
	}
	return ""
}
