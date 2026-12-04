package music

import (
	"context"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/identify/match"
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
	named := parse.Parse(folder).Identity
	artist, album := strings.TrimSpace(named.Artist), strings.TrimSpace(named.Album)
	if artist == "" || album == "" || named.Discography || placeholderValues[strings.ToLower(artist)] {
		return "", nil
	}
	matches, err := lookup.Search(ctx, musicbrainz.PriorityIdentify, artist, album, folderReleaseSearchLimit)
	if err != nil {
		return "", fmt.Errorf("music: folder release %q: %w", folder, err)
	}
	read := 0
	for _, group := range matches {
		if match.EditPenalty(album, group.Title) > folderReleaseNamePenalty ||
			min(artistPenalty(artist, group.ArtistCredit), artistPenalty(artist, group.ArtistNames)) > folderReleaseNamePenalty {
			continue
		}
		if read == folderReleaseGroupsRead {
			break
		}
		read++
		releases, err := lookup.Releases(ctx, musicbrainz.PriorityIdentify, group.MBID)
		if err != nil {
			return "", fmt.Errorf("music: folder release %q: releases of %s: %w", folder, group.MBID, err)
		}
		for _, release := range releases {
			if trackCountClose(owedTracks(release), files) {
				return group.MBID, nil
			}
		}
	}
	return "", nil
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
