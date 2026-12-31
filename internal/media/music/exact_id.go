package music

import (
	"cmp"
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
	"github.com/makearr/Solarr/internal/platform/httpx"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// Exact-id recall: a folder's ISRCs and Spotify links name recordings, and the release groups most of them are on
// are scored like any other candidate, never taken on the ids' word. The bounds are SoulSync's (ATTRIBUTION.md).
const (
	// exactIDLookups is how many files of a folder are resolved.
	exactIDLookups = 5
	// exactIDShare is the part of the resolved files a release group must hold to be recalled.
	exactIDShare = 0.6
	// exactIDGroups bounds how many groups tied for the most files are recalled.
	exactIDGroups = 4
)

// ISRCLookup answers the recordings of an ISRC; musicbrainz.Provider implements it.
type ISRCLookup interface {
	ISRC(ctx context.Context, priority musicbrainz.Priority, isrc string) ([]musicbrainz.RecordingMatch, error)
}

// LinkLookup resolves a Spotify track id to its ISRC and its album's UPC, with the user's own credential.
type LinkLookup interface {
	Configured() bool
	SpotifyTrack(ctx context.Context, id string) (isrc, upc string, err error)
}

var (
	isrcPattern    = regexp.MustCompile(`^[A-Z]{2}[A-Z0-9]{3}[0-9]{7}$`)
	spotifyPattern = regexp.MustCompile(`(?:open\.spotify\.com/(?:intl-[a-z\-]+/)?track/|spotify:track:)([A-Za-z0-9]{10,})`)
)

// isrcCode is the first well-formed ISRC of a tag's value, "" without one.
func isrcCode(value string) string {
	for _, part := range strings.FieldsFunc(value, func(r rune) bool { return r == ';' || r == '/' || r == ',' }) {
		code := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(part), "-", ""))
		if isrcPattern.MatchString(code) {
			return code
		}
	}
	return ""
}

// spotifyTrack is the track id of a Spotify link in the tags a downloader writes one to.
func spotifyTrack(tags mediatool.Tags) string {
	for _, name := range []string{"comment", "description", "url", "source", "website", "wwwaudiofile", "woas"} {
		if found := spotifyPattern.FindStringSubmatch(tags.First(name)); found != nil {
			return found[1]
		}
	}
	return ""
}

// trackCodes are a release track's well-formed ISRCs.
func trackCodes(track musicbrainz.Track) []string {
	var codes []string
	for _, value := range track.ISRCs {
		if code := isrcCode(value); code != "" && !slices.Contains(codes, code) {
			codes = append(codes, code)
		}
	}
	return codes
}

type exactGroup struct {
	recalled
	files int
}

// lookupFailures is told of a folder's first failed id lookup; a lookup that can be told is optional.
type lookupFailures interface {
	ExactIDFailed(ctx context.Context, err error)
}

// failed says an error is worth telling: an unknown id, no source to ask and a cancelled import are not.
func failed(err error) bool {
	return err != nil && !errors.Is(err, musicbrainz.ErrNotFound) && !errors.Is(err, musicbrainz.ErrNoCapableSource) &&
		!errors.Is(err, context.Canceled) && !httpx.IsNotFound(err)
}

// exactIDRecall resolves the folder's ids; a lookup that fails only means this rung says less.
func exactIDRecall(ctx context.Context, lookup AlbumLookup, priority musicbrainz.Priority, locals []LocalTrack) []recalled {
	byISRC, _ := lookup.(ISRCLookup)
	byLink, _ := lookup.(LinkLookup)
	if byLink != nil && !byLink.Configured() {
		byLink = nil
	}
	var groups []*exactGroup
	index := map[string]*exactGroup{}
	spent, resolved := 0, 0
	seen := map[string]bool{}
	var failure error
	note := func(err error) {
		if failure == nil && failed(err) {
			failure = err
		}
	}
	for _, local := range locals {
		isrc, link := local.ISRC, local.SpotifyTrack
		if byLink == nil {
			link = ""
		}
		key := cmp.Or(link, isrc)
		if key == "" || seen[key] || spent == exactIDLookups {
			continue
		}
		seen[key] = true
		spent++
		found := map[string]recalled{}
		add := func(group musicbrainz.ReleaseGroup, credit, names string) {
			if group.MBID != "" {
				found[group.MBID] = recalled{group: group, credit: credit, names: names, recall: RecallExactID, known: credit != ""}
			}
		}
		if link != "" {
			linked, upc, err := byLink.SpotifyTrack(ctx, link)
			note(err)
			if err == nil {
				isrc = cmp.Or(isrcCode(linked), isrc)
				if barcode := barcodeDigits(upc); barcode != "" {
					matches, err := lookup.SearchReleases(ctx, priority, musicbrainz.ReleaseQuery{Barcode: barcode}, albumSearchLimit)
					note(err)
					if err == nil {
						for _, match := range matches {
							add(match.ReleaseGroup, match.ArtistCredit, match.ArtistNames)
						}
					}
				}
			}
		}
		if byISRC != nil && isrc != "" {
			recordings, err := byISRC.ISRC(ctx, priority, isrc)
			note(err)
			for _, recording := range recordings {
				for _, group := range recording.ReleaseGroups {
					add(group, creditNames(group.ArtistCredit), artistNames(group.ArtistCredit))
				}
			}
		}
		if len(found) == 0 {
			continue
		}
		resolved++
		for mbid, group := range found {
			held, known := index[mbid]
			if !known {
				held = &exactGroup{recalled: group}
				index[mbid] = held
				groups = append(groups, held)
			}
			held.files++
		}
	}
	if told, ok := lookup.(lookupFailures); ok && failure != nil {
		told.ExactIDFailed(ctx, failure)
	}
	most := 0
	for _, group := range groups {
		most = max(most, group.files)
	}
	if resolved == 0 || float64(most) < exactIDShare*float64(resolved) {
		return nil
	}
	groups = slices.DeleteFunc(groups, func(group *exactGroup) bool { return group.files < most })
	// The maps above have no order of their own: studio albums first, then the earliest, then the id.
	slices.SortFunc(groups, func(a, b *exactGroup) int {
		return cmp.Or(cmp.Compare(releaseTypePenalty(a.group), releaseTypePenalty(b.group)),
			compareDates(a.group.FirstReleaseDate, b.group.FirstReleaseDate), strings.Compare(a.group.MBID, b.group.MBID))
	})
	out := make([]recalled, 0, exactIDGroups)
	for _, group := range groups[:min(len(groups), exactIDGroups)] {
		out = append(out, group.recalled)
	}
	return out
}
