// Package releasename reads what a release name follows and carries, the same way for every media type: its
// convention, group, revision, multi-episode range, edition and cut. The title and the numbering stay with each type's
// parser.
package releasename

import (
	"regexp"
	"strings"
	"unicode"
)

// Convention is the naming habit a release follows; empty when the name shows none.
type Convention string

// The conventions.
const (
	Scene      Convention = "scene"
	P2P        Convention = "p2p"
	Fansub     Convention = "fansub"
	Disc       Convention = "disc"
	MusicScene Convention = "music_scene"
	Web        Convention = "web"
)

// JunkSuffixes matches the tags posters and indexers append after the group, which are never one.
const JunkSuffixes = `(-(RP|1|\[N-Z-B\]|NZBGeek|Obfuscated|Obfuscation|Scrambled|sample|Pre|postbot|xpost|Rakuv[a-z0-9]*|WhiteRev|BUYMORE|AsRequested|AlternativeToRequested|GEROV|Z0iDS3N|Chamele0n|4P|4Planet|AlteZachen|RePACKPOST))+$`

// Release is what one name says of how it was released.
type Release struct {
	Convention Convention
	Group      string
	Revision   Revision
	// FirstEpisode and LastEpisode are the range of a name that holds several; zero for one or none.
	FirstEpisode, LastEpisode int
	// Edition is a special edition ("Remastered", "Deluxe"); Cut is another version of the picture ("Extended").
	Edition, Cut string
}

// GroupKey is the group in the form two spellings of it share, empty for none.
func (r Release) GroupKey() string {
	return strings.Map(func(c rune) rune {
		if c == ' ' || c == '.' || c == '-' || c == '_' {
			return -1
		}
		return c
	}, strings.ToLower(r.Group))
}

// WithEpisodes sets the range the numbers span.
func (r Release) WithEpisodes(numbers []int) Release {
	if len(numbers) > 1 {
		r.FirstEpisode, r.LastEpisode = numbers[0], numbers[0]
		for _, number := range numbers[1:] {
			r.FirstEpisode, r.LastEpisode = min(r.FirstEpisode, number), max(r.LastEpisode, number)
		}
	}
	return r
}

var (
	discRe        = regexp.MustCompile(`(?i)(?:^|[\s._\[(-])(?:(?:bd|uhd)[\s._-]?)?remux(?:$|[\s._\])-])|\bbdmv\b|\bcomplete[\s._-]+(?:uhd[\s._-]+)?blu-?ray\b|\bbd(?:25|50|66|100)\b|\.(?:iso|m2ts)$`)
	leadingTagRe  = regexp.MustCompile(`^\[[^\]]+\]`)
	fansubMarkRe  = regexp.MustCompile(`\[[0-9A-Fa-f]{8}\]|[\s_]-[\s_]\d{1,4}(?:v\d)?(?:[\s_\[(.]|$)|[\[(](?:\d{3,4}p|BD|WEB)[^\])]*[\])]`)
	musicSourceRe = regexp.MustCompile(`(?i)-(?:\(?[A-Z0-9_]+\)?-)?(?:WEB|CD|CDM|CDS|CDR|CDA|CDEP|VINYL|SACD|DAB|SAT|FM|CABLE|TAPE|CASSETTE|LP|EP|BOOTLEG|2CD|3CD|DVDA)(?:-[A-Z0-9_]+)*?-(?:19|20)\d\d-[A-Za-z0-9_]+(?:_INT)?$|-(?:19|20)\d\d-[A-Za-z0-9]+$`)
	videoRe       = regexp.MustCompile(`(?i)(?:^|[\s._\[(-])(?:\d{3,4}[pi]|x26[45]|h[ .]?26[45]|xvid|divx|hevc|avc|av1|hdtv|bluray|blu-ray|bdrip|brrip|dvdrip|web[-. ]?dl|webrip|web)(?:$|[\s._\])-])`)
	webRe         = regexp.MustCompile(`(?i)(?:^|[\s._\[(-])web[-. ]?(?:dl|rip)(?:$|[\s._\])-])`)
	p2pMarkRe     = regexp.MustCompile(`(?i)\s|[\[\](){}]|h\.26[45]|(?:^|[\s._-])(?:ddp|dd\+|atmos)`)
	groupTailRe   = regexp.MustCompile(`-[A-Za-z0-9]{2,}(?:\.[a-z0-9]{2,4})?$`)
)

// Read classifies a release name; group is what the caller's own reading of the name credits.
func Read(name, group string) Release {
	name = strings.TrimSpace(name)
	release := Release{Group: group, Revision: ReadRevision(name, VideoTokens)}
	release.Edition, release.Cut = editionAndCut(name)
	release.Convention = conventionOf(name)
	return release
}

// ReadAudio is Read for a music or spoken-word name, whose "V2" is an encoder preset and no revision.
func ReadAudio(name, group string) Release {
	release := Read(name, group)
	release.Revision = ReadRevision(name, AudioTokens)
	return release
}

func conventionOf(name string) Convention {
	video := videoRe.MatchString(name)
	switch {
	case leadingTagRe.MatchString(name) && fansubMarkRe.MatchString(name):
		return Fansub
	case discRe.MatchString(name):
		return Disc
	case !strings.ContainsRune(name, ' ') && !hasResolution(name) && musicSourceRe.MatchString(trimExtension(name)):
		return MusicScene
	case webRe.MatchString(name):
		return Web
	case !video:
		return ""
	case !p2pMarkRe.MatchString(name) && groupTailRe.MatchString(name):
		return Scene
	default:
		return P2P
	}
}

var (
	resolutionRe = regexp.MustCompile(`(?i)(?:^|[\s._\[(-])(?:\d{3,4}[pi]|x26[45]|h[ .]?26[45]|xvid)(?:$|[\s._\])-])`)
	extensionRe  = regexp.MustCompile(`(?i)\.(?:mp3|flac|m4a|m4b|ogg|opus|wav|nzb|torrent|zip|rar)$`)
)

func hasResolution(name string) bool { return resolutionRe.MatchString(name) }

func trimExtension(name string) string { return extensionRe.ReplaceAllString(name, "") }

// bareFolders are folder names that sort files and say nothing of what is in them.
var bareFolders = map[string]bool{
	"downloads": true, "download": true, "incoming": true, "complete": true, "completed": true, "temp": true, "tmp": true, "new": true,
	"movies": true, "films": true, "film": true, "series": true, "shows": true, "video": true, "videos": true,
	"media": true, "unsorted": true, "misc": true, "other": true,
}

// FolderSaysNothing reports a folder name that is no title by itself: one that only sorts files, one or two letters,
// or a single digit. Two digits and more can be a title.
func FolderSaysNothing(name string) bool {
	letters, digits := 0, 0
	for _, r := range name {
		switch {
		case unicode.IsLetter(r):
			letters++
		case unicode.IsDigit(r):
			digits++
		}
	}
	return digits < 2 && letters < 3 || bareFolders[strings.ToLower(strings.TrimSpace(name))]
}
