package music

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/match"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
)

// PassTrack identifies a file on its own when its folder did not settle as an album: a playlist,
// a file Lidarr sorted into the wrong album (the folder is a hint, never a certainty).
const PassTrack = "track_match"

// StrategyTrack is the per-track pass's name in an Identification.
const StrategyTrack = "track"

// StrategySibling is the folder-sibling pass's name in an Identification.
const StrategySibling = "sibling"

const (
	// trackKnownConfidence is a recording the file's own fingerprint or embedded id names.
	trackKnownConfidence = 0.95
	// trackSearchedConfidence is a recording found by artist, title and a length within trackLengthTolerance.
	trackSearchedConfidence = 0.92
	// trackLengthTolerance is how far a searched recording's length may be from the file's.
	trackLengthTolerance = 5 * time.Second
	// trackTitlePenalty is the most a searched recording's title may differ from the file's.
	trackTitlePenalty = 0.15
	// trackSearchLimit bounds one recording search; wide, since the length is checked only afterwards.
	trackSearchLimit = 25
)

// TrackLookup is what per-track identification asks the metadata sources; musicbrainz.Provider implements it.
type TrackLookup interface {
	SearchRecordings(ctx context.Context, priority musicbrainz.Priority, artist, title string, limit int) ([]musicbrainz.RecordingMatch, error)
	Recording(ctx context.Context, priority musicbrainz.Priority, mbid string) (musicbrainz.RecordingMatch, error)
}

// trackPass identifies each pending file by its recording, then places it on the album that
// recording belongs to: the one the folder or siblings name when the recording is on it, else
// the artist's own earliest studio album before an EP, a single or a compilation.
func (m Matcher) trackPass(ctx context.Context, out *batchResult, files []pendingFile) []pendingFile {
	var hints []string
	if sibling, agreed := soleSiblingIdentity(out.links); agreed && sibling.Provider == ProviderReleaseGroup {
		hints = append(hints, sibling.ExternalID)
	}
	siblingTitles := m.albumTitles(ctx, hints)
	var pending []pendingFile
	for _, file := range files {
		one := out.observed[file.index]
		local := ReadLocalTrack(one.Probe.Tags, one.Probe.Measured, one.File.RelPath)
		recordings, confidence, unanswered := m.recordingsFor(ctx, file, local)
		if unanswered {
			out.unanswered[file.index] = true
		}
		home, recording, found := homeGroup(recordings, local, hints)
		// A file stays with the album its folder's files agree on when that album has its song, or
		// when only a title search points elsewhere: one song has many takes and many entries.
		if found && len(hints) > 0 && !slices.Contains(hints, home.MBID) &&
			(confidence < trackKnownConfidence || onAlbum(local.Title, siblingTitles)) {
			found = false
		}
		if !found {
			out.note(file.index, library.AttemptPass{Pass: PassTrack, Outcome: PassOutcomeNone})
			pending = append(pending, file)
			continue
		}
		candidate := model.Identification{
			Strategy:   StrategyTrack,
			ExternalID: &model.ExternalID{Provider: ProviderReleaseGroup, ExternalID: home.MBID, Confidence: confidence},
			Precedence: model.PrecedenceSearched,
			Confidence: confidence,
			Evidence: []model.MatchEvidence{
				{Kind: EvidenceTitle, Detail: home.Title},
				{Kind: EvidenceReleaseType, Detail: home.PrimaryType},
				{Kind: EvidenceRecording, Detail: recording.RecordingMBID},
			},
		}
		candidate.Evidence = append(candidate.Evidence, model.ExternalID{Date: home.FirstReleaseDate}.Evidence()...)
		out.note(file.index, library.AttemptPass{
			Pass: PassTrack, Outcome: PassOutcomeIdentified,
			Candidates: library.AttemptCandidatesFrom([]model.Identification{candidate}),
		})
		out.identify(file.index, library.WorkLink{
			Provider: ProviderReleaseGroup, ExternalID: home.MBID, Confidence: confidence,
			Work:         library.WorkIdentity{MediaType: "music", CanonicalTitle: home.Title, SortTitle: library.SortTitle(home.Title)},
			RootFolderID: out.rootFolderID, MediaObjectID: out.mediaObjectIDs[file.index],
		}, TrackFile{MediaObjectID: out.mediaObjectIDs[file.index], Title: local.Title.Value, RecordingMBID: recording.RecordingMBID})
	}
	return pending
}

// onAlbum is a file titled as a track of the album, qualifiers aside unless they name another
// recording: "Tanup de Becifon (Club Mix)" is not the album's "Tanup de Becifon" (Hafenav), while
// "A Mobanif Finuv (You Rinu Me Nucu Like)" is its "(You Rinu Me Nucu Like) A Mobanif Finuv".
func onAlbum(title Claim, albumTitles []string) bool {
	return title.present() && slices.ContainsFunc(albumTitles, func(track string) bool {
		return match.EditPenalty(title.Value, track) <= trackTitlePenalty ||
			sameTrackTitle(title.Value, track) && versionOf(title.Value) == versionOf(track)
	})
}

// versionWords mark a bracketed qualifier as another recording of the song, not a description of it.
var versionWords = []string{"mix", "remix", "live", "instrumental", "acapella", "a cappella", "demo", "karaoke", "dub", "acoustic", "unplugged"}

// versionOf is the version words a title's qualifiers carry, sorted, "" for the song itself.
func versionOf(title string) string {
	_, qualifiers := splitQualifiers(title)
	qualifiers = strings.ToLower(qualifiers)
	var found []string
	for _, word := range versionWords {
		if strings.Contains(qualifiers, word) && !slices.Contains(found, word) {
			found = append(found, word)
		}
	}
	slices.Sort(found)
	return strings.Join(found, " ")
}

// albumTitles are the track titles of every release of the given release groups, from the cache
// album matching filled; nil without an album lookup.
func (m Matcher) albumTitles(ctx context.Context, groups []string) []string {
	if m.albums == nil {
		return nil
	}
	var titles []string
	for _, group := range groups {
		releases, err := m.albums.Releases(ctx, musicbrainz.PriorityIdentify, group)
		if err != nil {
			continue
		}
		for _, release := range releases {
			for _, medium := range release.Media {
				for _, track := range medium.Tracks {
					titles = append(titles, track.Title)
				}
			}
		}
	}
	return titles
}

// recordingsFor answers what recording the file is: every one its fingerprint or embedded id names,
// else the recordings a search finds by its artist and title at its length.
func (m Matcher) recordingsFor(ctx context.Context, file pendingFile, local LocalTrack) (recordings []musicbrainz.RecordingMatch, confidence float64, unanswered bool) {
	var known []musicbrainz.RecordingMatch
	for _, mbid := range append(slices.Clone(file.recordings), local.RecordingMBID) {
		if mbid == "" || slices.ContainsFunc(known, func(r musicbrainz.RecordingMatch) bool { return r.RecordingMBID == mbid }) {
			continue
		}
		// One lookup failing, or 404 for a retired id, leaves the file's other names to answer.
		recording, err := m.tracks.Recording(ctx, musicbrainz.PriorityIdentify, mbid)
		// A fingerprint's link to a song of another title is a wrong link, not this file (a live
		// "Zacami of Lupidegep" named for "Tusa I'fi Zoke", 2026-09-27).
		if err == nil && len(recording.ReleaseGroups) > 0 && (!local.Title.present() || sameTrackTitle(local.Title.Value, recording.Title)) {
			known = append(known, recording)
		}
	}
	exact := slices.ContainsFunc(known, func(r musicbrainz.RecordingMatch) bool {
		return !local.Title.present() || match.EditPenalty(local.Title.Value, r.Title) <= trackTitlePenalty
	})
	if exact {
		return known, trackKnownConfidence, false
	}
	// Named only as a qualified version -- an instrumental for a sung file -- the search may still
	// find the exact song; both are ranked together.
	searched, err := m.searchedRecordings(ctx, local)
	switch {
	case len(known) > 0:
		return append(known, searched...), trackKnownConfidence, err != nil
	case len(searched) > 0:
		return searched, trackSearchedConfidence, false
	}
	return nil, 0, err != nil
}

// searchedRecordings are the recordings a search finds by the file's artist and title at its length.
func (m Matcher) searchedRecordings(ctx context.Context, local LocalTrack) ([]musicbrainz.RecordingMatch, error) {
	if !local.Title.present() || !local.Artist.present() || local.Duration <= 0 {
		return nil, nil
	}
	// The search only has to bring the candidate: the title without its qualifiers and the first credited artist, since
	// the phrase must match MusicBrainz's own spelling. Every local check below still decides.
	title := local.Title.Value
	if core := titleCore(title); core != "" {
		title = core
	}
	fitting, err := m.searchFitting(ctx, local, local.Artist.Value, title)
	if err != nil || len(fitting) > 0 || !local.TrackArtist.present() || firstCredit(local.TrackArtist.Value) == firstCredit(local.Artist.Value) {
		return fitting, err
	}
	// The album artist found nothing: the track's own artist may be the one MusicBrainz credits.
	return m.searchFitting(ctx, local, local.TrackArtist.Value, title)
}

// searchFitting searches by the first credit of artist and keeps the recordings that fit the file's length, title and artist.
func (m Matcher) searchFitting(ctx context.Context, local LocalTrack, artist, title string) ([]musicbrainz.RecordingMatch, error) {
	found, err := m.tracks.SearchRecordings(ctx, musicbrainz.PriorityIdentify, firstCredit(artist), title, trackSearchLimit)
	if err != nil {
		return nil, err
	}
	var fitting []musicbrainz.RecordingMatch
	for _, recording := range found {
		length := time.Duration(recording.DurationMs) * time.Millisecond
		if recording.DurationMs > 0 && (length-local.Duration).Abs() <= trackLengthTolerance &&
			sameTrackTitle(local.Title.Value, recording.Title) &&
			artistPenalty(artist, recording.ArtistCredit) <= maxArtistPenalty {
			fitting = append(fitting, recording)
		}
	}
	return fitting, nil
}

// homeGroup chooses the album among every release group the recordings are on -- one the album pass
// placed the folder on without this file counts too: another of its editions carries the recording.
func homeGroup(
	recordings []musicbrainz.RecordingMatch, local LocalTrack, hints []string,
) (musicbrainz.ReleaseGroup, musicbrainz.RecordingMatch, bool) {
	type option struct {
		group     musicbrainz.ReleaseGroup
		recording musicbrainz.RecordingMatch
	}
	named := []string{local.Album.Value, cleanAlbumTag(local.Album.Value), local.FolderAlbum}
	hinted := func(group musicbrainz.ReleaseGroup) int {
		if slices.Contains(hints, group.MBID) || slices.ContainsFunc(named, func(title string) bool {
			return title != "" && match.EditPenalty(title, group.Title) <= distanceEpsilon
		}) {
			return 0
		}
		return 1
	}
	var options []option
	for _, recording := range recordings {
		for _, group := range recording.ReleaseGroups {
			options = append(options, option{group: group, recording: recording})
		}
	}
	if len(options) == 0 {
		return musicbrainz.ReleaseGroup{}, musicbrainz.RecordingMatch{}, false
	}
	// A release group credited to someone else, Various Artists above all, is a compilation of the
	// track whatever MusicBrainz calls it.
	foreign := func(group musicbrainz.ReleaseGroup) int {
		if len(group.ArtistCredit) == 0 {
			return 0
		}
		for _, credit := range group.ArtistCredit {
			if credit.MBID != variousArtistsMBID && local.Artist.present() &&
				min(artistPenalty(local.Artist.Value, credit.Name), artistPenalty(local.Artist.Value, credit.ArtistName)) <= maxArtistPenalty {
				return 0
			}
		}
		return 1
	}
	// A recording titled exactly as the file beats one matching only without its qualifiers:
	// "Masosa All the Sece" is not its instrumental.
	qualified := func(recording musicbrainz.RecordingMatch) int {
		if !local.Title.present() || match.EditPenalty(local.Title.Value, recording.Title) <= trackTitlePenalty {
			return 0
		}
		return 1
	}
	best := slices.MinFunc(options, func(a, b option) int {
		return cmp.Or(
			cmp.Compare(hinted(a.group), hinted(b.group)),
			cmp.Compare(foreign(a.group), foreign(b.group)),
			cmp.Compare(releaseTypePenalty(a.group), releaseTypePenalty(b.group)),
			cmp.Compare(qualified(a.recording), qualified(b.recording)),
			compareDates(a.group.FirstReleaseDate, b.group.FirstReleaseDate),
			strings.Compare(a.group.MBID, b.group.MBID),
		)
	})
	return best.group, best.recording, true
}

// sameTrackTitle is one song's title however it is qualified: "Pimeku (radio edit)" is "Levels".
func sameTrackTitle(a, b string) bool {
	if match.EditPenalty(a, b) <= trackTitlePenalty {
		return true
	}
	coreA, coreB := titleCore(a), titleCore(b)
	return coreA != "" && coreB != "" && match.EditPenalty(coreA, coreB) <= trackTitlePenalty
}

// titleCore is a title without its bracketed qualifiers.
func titleCore(title string) string {
	core, _ := splitQualifiers(title)
	return core
}

// splitQualifiers separates a title from the text inside its brackets.
func splitQualifiers(title string) (core, qualifiers string) {
	var outside, inside strings.Builder
	depth := 0
	for _, r := range title {
		switch r {
		case '(', '[', '{':
			depth++
			inside.WriteRune(' ')
		case ')', ']', '}':
			depth = max(0, depth-1)
		default:
			if depth == 0 {
				outside.WriteRune(r)
			} else {
				inside.WriteRune(r)
			}
		}
	}
	return strings.TrimSpace(outside.String()), strings.TrimSpace(inside.String())
}

// compareDates orders partial dates earliest first, an unknown date last.
func compareDates(a, b string) int {
	switch {
	case a == b:
		return 0
	case a == "":
		return 1
	case b == "":
		return -1
	}
	return strings.Compare(a, b)
}

// firstCredit is the first artist of a joined credit ("A feat. B" is "A"), spelled as written.
func firstCredit(credit string) string {
	lower := strings.ToLower(credit)
	if len(lower) != len(credit) {
		return credit
	}
	cut := len(credit)
	for _, separator := range artistSeparators {
		if index := strings.Index(lower, separator); index > 0 {
			cut = min(cut, index)
		}
	}
	if first := strings.TrimSpace(credit[:cut]); first != "" {
		return first
	}
	return credit
}
