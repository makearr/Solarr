package music

import (
	"cmp"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/identify/match"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
)

// Album matching scores a folder against whole tracklists: documentation/internals/music-identification.md.
const (
	// albumAcceptDistance is the most a release's gate distance may be and still be accepted.
	albumAcceptDistance = 0.20
	// minMappedFraction of the folder's files must land on a track of the release.
	minMappedFraction = 0.6
	// maxArtistPenalty beyond which the credited artist is clearly someone else.
	maxArtistPenalty = 0.4
	// winnerMargin the best release must lead a different release group's best by.
	winnerMargin = 0.05
	// namedAlbumPenalty is how far an album title may be from the one the files give and still be named by them.
	namedAlbumPenalty = 0.1
	// supportTitlePenalty and supportPairDistance bound a pair that counts as supported.
	supportTitlePenalty = 0.35
	supportPairDistance = 0.40
	// durationGrace is ignored; the penalty then ramps to full over durationWindow.
	durationGrace  = 10 * time.Second
	durationWindow = 30 * time.Second
	// durationConflict apart, a same-named track is a different recording (a live take).
	durationConflict = 30 * time.Second
	// maxContradictedShare of a folder's files may be refuted before the release is vetoed,
	// so one file with a hidden track appended cannot sink a whole album.
	maxContradictedShare = 0.25
	// unmappedCost is what the assignment pays to leave a file or a track unpaired.
	unmappedCost = 2.0
	// parsedDampening halves how much a value parsed from a path counts against a tag.
	parsedDampening = 0.5
	// distanceEpsilon treats floating-point near-equal distances as a tie.
	distanceEpsilon = 1e-6
	// variousArtistsMBID is MusicBrainz's special "Various Artists" artist.
	variousArtistsMBID = "89ad4ac3-39f7-470e-963a-56509c546377"
)

// Provenance is where a claimed value came from; weaker evidence counts for less.
type Provenance int

const (
	// ProvenanceAbsent means nothing claimed a value.
	ProvenanceAbsent Provenance = iota
	// ProvenancePlaceholder is a value that says nothing ("Unknown Artist"); it abstains.
	ProvenancePlaceholder
	// ProvenanceParsed is a value read from the file or folder name.
	ProvenanceParsed
	// ProvenanceTag is a value read from the file's own tags.
	ProvenanceTag
)

// Claim is one value a file makes about itself.
type Claim struct {
	Value      string
	Provenance Provenance
}

// present reports whether the claim may take part in matching at all.
func (c Claim) present() bool {
	return c.Value != "" && (c.Provenance == ProvenanceTag || c.Provenance == ProvenanceParsed)
}

// LocalTrack is one file of a folder, as album matching sees it.
type LocalTrack struct {
	Title, Artist, Album Claim
	// TrackArtist is the artist tag itself, which differs from Artist when an album-artist tag leads.
	TrackArtist Claim
	Disc, Track int
	// Year is the edition's own date, OriginalYear the first release's.
	Year, OriginalYear int
	Duration           time.Duration
	RecordingMBID      string
	// Barcode is the digits of the barcode tag, CatalogNumber the label's number, TrackTotal the album's track count
	// as the file states it; each is empty or 0 when the file does not say.
	Barcode, CatalogNumber string
	TrackTotal             int
	// ISRC names the recording; SpotifyTrack is the id of a Spotify link a tag carries.
	ISRC, SpotifyTrack string
	// FolderAlbum is the album the folder's name gives, searched and scored beside the tag's.
	FolderAlbum string
	// Path is the file within its unit, which tells a second copy by its name.
	Path string
}

// AlbumCandidate is one release to score, with the release group it belongs to.
type AlbumCandidate struct {
	ReleaseGroup musicbrainz.ReleaseGroup
	ArtistCredit string
	// ArtistNames are the credited artists' own names: a tag with the current name fits a credit under an older one.
	ArtistNames string
	Release     musicbrainz.Release
	// Recall is how the release group was found: sibling, barcode, album_tags or recording_search.
	Recall string
}

// dimension is one weighted part of a distance; the order fixes the summation order.
type dimension int

const (
	dimensionArtist dimension = iota
	dimensionAlbum
	dimensionYear
	dimensionTracks
	dimensionMissingTracks
	dimensionUnmatchedTracks
	dimensionTrackTitle
	dimensionTrackLength
	dimensionTrackIndex
	dimensionRecordingID
	dimensionReleaseType
	dimensionEdition
	dimensionCount
)

var dimensionWeights = [dimensionCount]float64{
	dimensionArtist: 3, dimensionAlbum: 3, dimensionYear: 1, dimensionTracks: 2,
	dimensionMissingTracks: 0.6, dimensionUnmatchedTracks: 0.9,
	dimensionTrackTitle: 3, dimensionTrackLength: 2, dimensionTrackIndex: 1, dimensionRecordingID: 10,
	dimensionReleaseType: 3, dimensionEdition: 3,
}

// distance collects penalties in [0,1] per dimension; normalized is their weighted mean.
type distance struct {
	penalties [dimensionCount][]float64
}

func (d *distance) add(dim dimension, penalty float64) {
	d.penalties[dim] = append(d.penalties[dim], penalty)
}

func (d *distance) addBool(dim dimension, mismatch bool) {
	penalty := 0.0
	if mismatch {
		penalty = 1
	}
	d.add(dim, penalty)
}

func (d distance) normalized(exclude ...dimension) float64 {
	var sum, weight float64
	for dim := range dimensionCount {
		if slices.Contains(exclude, dim) {
			continue
		}
		for _, penalty := range d.penalties[dim] {
			sum += penalty * dimensionWeights[dim]
			weight += dimensionWeights[dim]
		}
	}
	if weight == 0 {
		return 1
	}
	return sum / weight
}

// dampened makes a parsed value's penalty count at half strength, floored so an exact
// parse still stays weaker than an exact tag.
func dampened(penalty float64, provenance Provenance) float64 {
	if provenance != ProvenanceParsed {
		return penalty
	}
	return min(1, max(penalty/parsedDampening, (1-parsedDampening)*0.25))
}

// pairScore is one file against one track.
type pairScore struct {
	cost         float64
	titlePenalty float64
	hasTitles    bool
	conflict     bool
	sameRecord   bool
	// lengthAgrees: both have a duration and they differ by no more than durationGrace.
	lengthAgrees bool
	// costUntitled is cost with the title left out, for a release whose titles are written in another way.
	costUntitled float64
}

// scorePair judges one file against one track; localCore and trackCore are their titles' PressingCore, worked out once per title.
func scorePair(local LocalTrack, track musicbrainz.Track, disc, absolute int, localCore, trackCore string) pairScore {
	var d distance
	score := pairScore{}
	if local.Title.present() && track.Title != "" {
		penalty, known := match.Compare(local.Title.Value, track.Title)
		// "Song (2011 Remaster)" is "Song": a pressing's qualifier does not make another title.
		if localCore != "" && trackCore != "" && (localCore != local.Title.Value || trackCore != track.Title) {
			corePenalty, coreKnown := match.Compare(localCore, trackCore)
			penalty, known = min(penalty, corePenalty), known || coreKnown
		}
		// Titles in two writing systems say nothing: length, place and recording speak alone.
		if known {
			score.hasTitles, score.titlePenalty = true, penalty
			d.add(dimensionTrackTitle, dampened(penalty, local.Title.Provenance))
		}
	}
	if local.Duration > 0 && track.DurationMs > 0 {
		gap := (local.Duration - time.Duration(track.DurationMs)*time.Millisecond).Abs()
		score.conflict = gap > durationConflict
		score.lengthAgrees = gap <= durationGrace
		d.add(dimensionTrackLength, min(1, max(0, float64(gap-durationGrace)/float64(durationWindow))))
	}
	if local.Track > 0 {
		onPosition := local.Track == track.Position && (local.Disc == 0 || local.Disc == disc)
		d.addBool(dimensionTrackIndex, !onPosition && local.Track != absolute)
	}
	switch {
	case local.RecordingMBID != "" && track.RecordingMBID != "":
		score.sameRecord = local.RecordingMBID == track.RecordingMBID
		score.conflict = score.conflict || !score.sameRecord
		d.addBool(dimensionRecordingID, !score.sameRecord)
	case local.ISRC != "" && slices.Contains(trackCodes(track), local.ISRC):
		// Only agreement counts: one recording is released under several codes.
		score.sameRecord = true
		d.addBool(dimensionRecordingID, false)
	}
	score.cost = d.normalized()
	score.costUntitled = d.normalized(dimensionTrackTitle)
	return score
}

func (s pairScore) costOf(ignoreTitles bool) float64 {
	if ignoreTitles {
		return s.costUntitled
	}
	return s.cost
}

// supported reports a pair strong enough to count toward a quorum.
func (s pairScore) supported() bool {
	if s.sameRecord {
		return true
	}
	return s.hasTitles && s.titlePenalty <= supportTitlePenalty && s.cost <= supportPairDistance
}

// ReleaseScore is how well a folder fits one release.
type ReleaseScore struct {
	Candidate AlbumCandidate
	// Distance ranks releases; missing tracks never count, so a partial album still ranks.
	Distance float64
	// GateDistance decides acceptance; release type only ranks, it never gates.
	GateDistance float64
	Mapped       int
	Supported    int
	// LengthAgreed counts the mapped files whose length is within durationGrace of their track's.
	LengthAgreed int
	Accepted     bool
	// Contradicted is a same-named track with a different recording or a length far off.
	Contradicted bool
	// Tracks maps each local file index to its release track, a second copy to the track it copies; nil is unplaced.
	Tracks []*ReleaseTrack
}

// ReleaseTrack is one track of a release, located on its medium.
type ReleaseTrack struct {
	Disc          int
	Position      int
	Title         string
	RecordingMBID string
}

// tracklistFit is how a folder's files pair with one tracklist: the part of a release's score
// that depends on its tracks alone, shared by every pressing that has the same ones.
type tracklistFit struct {
	tracks       []*ReleaseTrack
	costs        []float64
	mapped       int
	supported    int
	lengthAgreed int
	trackCount   int
	contradicted bool
}

// tracklistKey identifies a tracklist by everything pairing reads: disc, position, title, length, recording.
func tracklistKey(release musicbrainz.Release) string {
	var key strings.Builder
	for _, medium := range release.Media {
		key.WriteString(strconv.Itoa(medium.Position))
		for _, track := range medium.Tracks {
			key.WriteString("\x1e" + strconv.Itoa(track.Position) + "\x1f" + track.Title + "\x1f" +
				strconv.FormatInt(track.DurationMs, 10) + "\x1f" + track.RecordingMBID + "\x1f" + strings.Join(track.ISRCs, ","))
		}
		key.WriteString("\x1d")
	}
	return key.String()
}

// fitTracklist pairs the files with a release's tracks by optimal assignment; ignoreTitles pairs by length, position and recording alone.
func fitTracklist(locals []LocalTrack, release musicbrainz.Release, ignoreTitles bool) tracklistFit {
	var tracks []ReleaseTrack
	var releaseTracks []musicbrainz.Track
	// The continuous number a file tagged "track 9 of the album" counts by: a pregap holds none.
	var absolutes []int
	mandatory := 0
	for _, medium := range release.Media {
		for _, track := range medium.Tracks {
			absolute := 0
			if !track.Optional {
				mandatory++
				absolute = mandatory
			}
			absolutes = append(absolutes, absolute)
			tracks = append(tracks, ReleaseTrack{
				Disc: medium.Position, Position: track.Position, Title: track.Title, RecordingMBID: track.RecordingMBID,
			})
			releaseTracks = append(releaseTracks, track)
		}
	}

	size := max(len(locals), len(tracks))
	cost := make([][]float64, size)
	pairs := make([][]pairScore, len(locals))
	contradictedFiles := 0
	for i := range cost {
		cost[i] = slices.Repeat([]float64{unmappedCost}, size)
	}
	localCores := make([]string, len(locals))
	for i, local := range locals {
		localCores[i] = match.PressingCore(local.Title.Value)
	}
	trackCores := make([]string, len(releaseTracks))
	for j, track := range releaseTracks {
		trackCores[j] = match.PressingCore(track.Title)
	}
	for i, local := range locals {
		pairs[i] = make([]pairScore, len(tracks))
		refuted, fits := false, false
		for j, track := range releaseTracks {
			pair := scorePair(local, track, tracks[j].Disc, absolutes[j], localCores[i], trackCores[j])
			pairs[i][j] = pair
			sameName := pair.hasTitles && pair.titlePenalty <= supportTitlePenalty
			if pair.conflict {
				refuted = refuted || sameName
				continue
			}
			fits = fits || sameName
			cost[i][j] = pair.costOf(ignoreTitles)
		}
		if refuted && !fits {
			contradictedFiles++
		}
	}

	fit := tracklistFit{
		tracks: make([]*ReleaseTrack, len(locals)), trackCount: len(tracks),
		contradicted: float64(contradictedFiles) > maxContradictedShare*float64(len(locals)),
	}
	for i, j := range match.Assign(cost) {
		if i >= len(locals) || j >= len(tracks) || pairs[i][j].conflict {
			continue
		}
		fit.tracks[i] = &tracks[j]
		fit.mapped++
		fit.costs = append(fit.costs, pairs[i][j].costOf(ignoreTitles))
		if pairs[i][j].lengthAgrees {
			fit.lengthAgreed++
		}
		if pairs[i][j].supported() {
			fit.supported++
		}
	}
	// A file left over that plainly is a paired track -- a second copy -- is placed on it without
	// scoring: four duplicated "Buhobuv Rezid" tracks otherwise went on to a demo bootleg.
	for i, pairsOfFile := range pairs {
		if fit.tracks[i] != nil {
			continue
		}
		best := -1
		for j, pair := range pairsOfFile {
			if pair.supported() && !pair.conflict && (best < 0 || pair.cost < pairsOfFile[best].cost) {
				best = j
			}
		}
		if best >= 0 {
			fit.tracks[i] = &tracks[best]
		}
	}
	// A pregap no file took is not a track the folder lacks.
	taken := map[*ReleaseTrack]bool{}
	for _, placed := range fit.tracks {
		taken[placed] = true
	}
	for j, track := range releaseTracks {
		if track.Optional && !taken[&tracks[j]] {
			fit.trackCount--
		}
	}
	return fit
}

// scoreRelease scores one release, pairing its tracklist once per distinct tracklist in fits:
// a group's pressings mostly share one, and pairing is the costly part (Kocose Cici, 2026-09-26).
func scoreRelease(locals []LocalTrack, facts folderFacts, candidate AlbumCandidate, fits map[string]tracklistFit) ReleaseScore {
	key := tracklistKey(candidate.Release)
	fit, found := fits[key]
	if !found {
		fit = fitTracklist(locals, candidate.Release, false)
		fits[key] = fit
	}
	// The album a download was grabbed as needs no readable titles: every file placed on a track of its own length,
	// with at least three files, is the acquisition's answer. No other recall may reason so (lengths agree with too many albums).
	structural := false
	if candidate.Recall == RecallGrabbed && fit.supported < min(2, len(locals)) {
		untitledKey := key + "\x00untitled"
		untitled, found := fits[untitledKey]
		if !found {
			untitled = fitTracklist(locals, candidate.Release, true)
			fits[untitledKey] = untitled
		}
		if structurallyFits(untitled, len(locals)) {
			fit, structural = untitled, true
		}
	}

	var d distance
	score := ReleaseScore{
		Candidate: candidate, Tracks: slices.Clone(fit.tracks), Contradicted: fit.contradicted,
		Mapped: fit.mapped, Supported: fit.supported, LengthAgreed: fit.lengthAgreed,
	}
	for _, cost := range fit.costs {
		d.add(dimensionTracks, cost)
	}

	artistOK := addAlbumDimensions(&d, facts, candidate)
	for range min(fit.trackCount-score.Mapped, len(locals)) {
		d.add(dimensionMissingTracks, 1)
	}
	for range len(locals) - score.Mapped {
		d.add(dimensionUnmatchedTracks, 1)
	}
	d.add(dimensionReleaseType, releaseTypePenalty(candidate.ReleaseGroup))

	score.Distance = d.normalized(dimensionMissingTracks)
	score.GateDistance = d.normalized(dimensionMissingTracks, dimensionReleaseType, dimensionEdition)
	if structural {
		// The titles and the album's name cannot be read against this release; the files' lengths and places speak.
		score.GateDistance = d.normalized(dimensionMissingTracks, dimensionReleaseType, dimensionEdition, dimensionTrackTitle, dimensionAlbum, dimensionArtist)
	}
	// Positions and lengths agree with too many albums; enough titles or recordings must too.
	quorum := structural || score.Supported >= min(2, len(locals))
	score.Accepted = len(locals) > 0 && !score.Contradicted && artistOK && quorum && !playlistOnCompilation(locals, facts, score) &&
		score.GateDistance <= albumAcceptDistance &&
		float64(score.Mapped)/float64(len(locals)) >= minMappedFraction
	return score
}

// structurallyFits is a fit that places every file on a track of its own length: three files at least, no more than the release has.
func structurallyFits(fit tracklistFit, files int) bool {
	return fit.mapped == files && fit.lengthAgreed == files && files >= 3 && files <= fit.trackCount
}

// playlistOnCompilation is a compilation the folder does not name, holding its files in another
// order than theirs: a playlist of hits it happens to contain, not the folder's album (XT/QK's
// "Essentials" on the box set "The Collection", 2026-09-27). Its tracks are identified one by one.
func playlistOnCompilation(locals []LocalTrack, facts folderFacts, score ReleaseScore) bool {
	if releaseTypePenalty(score.Candidate.ReleaseGroup) < 1 {
		return false
	}
	if (facts.album.present() || facts.folderAlbum != "") && albumTitlePenalty(facts, score.Candidate) <= namedAlbumPenalty {
		return false
	}
	claimed, agreeing := 0, 0
	for i, track := range score.Tracks {
		if track == nil || locals[i].Track == 0 {
			continue
		}
		claimed++
		if track.Position == locals[i].Track {
			agreeing++
		}
	}
	return claimed >= 3 && 2*agreeing < claimed
}

// addAlbumDimensions adds artist, album and year, answering whether the artist is plausible.
func addAlbumDimensions(d *distance, facts folderFacts, candidate AlbumCandidate) bool {
	artistOK := true
	if artist := facts.artist; artist.present() &&
		!isVariousArtists(candidate) && candidate.ArtistCredit != "" && comparableArtist(artist.Value, candidate) {
		penalty := artistPenalty(artist.Value, candidate.ArtistCredit)
		if candidate.ArtistNames != "" {
			penalty = min(penalty, artistPenalty(artist.Value, candidate.ArtistNames))
		}
		artistOK = penalty <= maxArtistPenalty
		if creditsFeature(artist.Value) != creditsFeature(candidate.ArtistCredit) {
			penalty = min(1, penalty+featuringMismatchPenalty)
		}
		d.add(dimensionArtist, dampened(penalty, artist.Provenance))
	}
	if album := facts.album; album.present() && comparableAlbum(facts, candidate) {
		d.add(dimensionAlbum, dampened(albumTitlePenalty(facts, candidate), album.Provenance))
	}
	// The files' date is compared with the pressing's. When they also carry a different original date, that is
	// compared with the group's first release, so a 2011 remaster tagged originaldate=1973 fits the 2011 pressing
	// and not the 1973 one. A single tagged date has no such twin and is compared as it always was.
	if year, releaseYear := facts.year, yearOf(candidate.Release.Date); year > 0 && releaseYear > 0 {
		d.add(dimensionYear, min(1, math.Abs(float64(year-releaseYear))/10))
	}
	if original, firstYear := facts.originalYear, yearOf(candidate.ReleaseGroup.FirstReleaseDate); original > 0 && original != facts.year && firstYear > 0 {
		d.add(dimensionYear, min(1, math.Abs(float64(original-firstYear))/10))
	}
	// An edition signal ranks editions of one album; the gate ignores it, since a rip may carry a wrong barcode.
	if facts.barcode != "" && barcodeKey(candidate.Release.Barcode) != "" {
		d.addBool(dimensionEdition, barcodeKey(candidate.Release.Barcode) != facts.barcode)
	}
	if count := trackCount(candidate.Release); facts.trackTotal > 0 && count > 0 {
		d.addBool(dimensionEdition, facts.trackTotal != count)
	}
	return artistOK
}

// albumTitlePenalty is how far the closest title the files give for their album is from the candidate's.
func albumTitlePenalty(facts folderFacts, candidate AlbumCandidate) float64 {
	penalty := 1.0
	for _, title := range facts.albumTitles {
		if title == "" {
			continue
		}
		for _, known := range albumNames(candidate) {
			penalty = min(penalty, match.EditPenalty(title, known))
		}
	}
	return penalty
}

// albumNames are the titles a candidate's album is known by: the pressing's, the group's and the group's aliases.
func albumNames(candidate AlbumCandidate) []string {
	return append([]string{candidate.Release.Title, candidate.ReleaseGroup.Title}, candidate.ReleaseGroup.Aliases...)
}

// comparableArtist says the artist the files give can be read against the candidate's credit or names.
func comparableArtist(artist string, candidate AlbumCandidate) bool {
	return !match.Incomparable(artist, candidate.ArtistCredit) || !match.Incomparable(artist, cmp.Or(candidate.ArtistNames, candidate.ArtistCredit))
}

// comparableAlbum says some title the files give can be read against the candidate's.
func comparableAlbum(facts folderFacts, candidate AlbumCandidate) bool {
	return slices.ContainsFunc(facts.albumTitles, func(title string) bool {
		return title != "" && slices.ContainsFunc(albumNames(candidate), func(known string) bool { return !match.Incomparable(title, known) })
	})
}

// artistPenalty is the closest of the whole credit and each credited name, so "A & B"
// still fits a folder tagged "A".
func artistPenalty(local, credit string) float64 {
	// A tribute or karaoke act is not the artist it is named after.
	if match.DerivativeAct(local, credit) {
		return 1
	}
	// A name in another writing system passes the gate and ranks below any that reads alike.
	if match.Incomparable(local, credit) {
		return maxArtistPenalty
	}
	best := match.EditPenalty(local, credit)
	for _, name := range splitArtists(credit) {
		best = min(best, match.EditPenalty(local, name))
	}
	for _, name := range splitArtists(local) {
		best = min(best, match.EditPenalty(name, credit))
	}
	return best
}

// featuringMismatchPenalty ranks the single credited as the file is above its "feat." twin without gating either.
const featuringMismatchPenalty = 0.2

func creditsFeature(credit string) bool {
	padded := " " + strings.ToLower(credit) + " "
	for _, marker := range []string{" feat. ", " feat ", " ft. ", " ft ", " featuring "} {
		if strings.Contains(padded, marker) {
			return true
		}
	}
	return false
}

var artistSeparators = []string{" feat. ", " feat ", " ft. ", " featuring ", " with ", " vs. ", " & ", ", ", " / ", "; ", " x ", " + "}

func splitArtists(credit string) []string {
	parts := []string{strings.ToLower(credit)}
	for _, separator := range artistSeparators {
		var next []string
		for _, part := range parts {
			next = append(next, strings.Split(part, separator)...)
		}
		parts = next
	}
	return parts
}

func isVariousArtists(candidate AlbumCandidate) bool {
	for _, credit := range candidate.ReleaseGroup.ArtistCredit {
		if credit.MBID == variousArtistsMBID {
			return true
		}
	}
	return strings.EqualFold(candidate.ArtistCredit, "Various Artists")
}

// derivedReleaseTypes are secondary types whose release re-presents music released first elsewhere.
var derivedReleaseTypes = []string{"Compilation", "Live", "Remix", "DJ-mix"}

// releaseTypePenalty prefers a studio album over an EP, then anything else, then a
// compilation, live, remix or DJ-mix release carrying the same title.
func releaseTypePenalty(rg musicbrainz.ReleaseGroup) float64 {
	for _, secondary := range rg.SecondaryTypes {
		if slices.ContainsFunc(derivedReleaseTypes, func(derived string) bool { return strings.EqualFold(secondary, derived) }) {
			return 1
		}
	}
	switch strings.ToLower(rg.PrimaryType) {
	case "album":
		return 0
	case "ep":
		return 0.3
	}
	return 0.5
}

// consensusClaim is the most common present value; ties go to the stronger provenance, then first seen.
func consensusClaim(locals []LocalTrack, of func(LocalTrack) Claim) Claim {
	counts := make(map[string]int)
	var order []Claim
	for _, local := range locals {
		claim := of(local)
		if !claim.present() {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(claim.Value))
		if counts[key] == 0 {
			order = append(order, claim)
		}
		counts[key]++
	}
	var best Claim
	bestCount := 0
	for _, claim := range order {
		count := counts[strings.ToLower(strings.TrimSpace(claim.Value))]
		if count > bestCount || (count == bestCount && claim.Provenance > best.Provenance) {
			best, bestCount = claim, count
		}
	}
	return best
}

func consensusYear(locals []LocalTrack, yearOf func(LocalTrack) int) int {
	counts := make(map[int]int)
	best, bestCount := 0, 0
	for _, local := range locals {
		year := yearOf(local)
		if year <= 0 {
			continue
		}
		counts[year]++
		if counts[year] > bestCount {
			best, bestCount = year, counts[year]
		}
	}
	return best
}

// consensusString is the non-empty value most files carry, the first seen winning a tie.
func consensusString(locals []LocalTrack, valueOf func(LocalTrack) string) string {
	counts := make(map[string]int)
	best, bestCount := "", 0
	for _, local := range locals {
		value := valueOf(local)
		if value == "" {
			continue
		}
		counts[value]++
		if counts[value] > bestCount {
			best, bestCount = value, counts[value]
		}
	}
	return best
}

// consensusTrackTotal is the track count most files that state one agree on.
func consensusTrackTotal(locals []LocalTrack) int {
	counts := make(map[int]int)
	best, bestCount := 0, 0
	for _, local := range locals {
		if local.TrackTotal <= 0 {
			continue
		}
		counts[local.TrackTotal]++
		if counts[local.TrackTotal] > bestCount {
			best, bestCount = local.TrackTotal, counts[local.TrackTotal]
		}
	}
	return best
}

// AlbumOutcome names what album matching concluded, so the manual queue can say why.
type AlbumOutcome string

const (
	// AlbumIdentified is one release group, decisively.
	AlbumIdentified AlbumOutcome = "identified"
	// AlbumNoCandidate is nothing recalled at all.
	AlbumNoCandidate AlbumOutcome = "no_candidate"
	// AlbumInsufficientEvidence is candidates, none fitting well enough.
	AlbumInsufficientEvidence AlbumOutcome = "insufficient_evidence"
	// AlbumAmbiguous is two different release groups fitting about equally well.
	AlbumAmbiguous AlbumOutcome = "ambiguous"
	// AlbumContradictory is a release the tags name, but the audio lengths or recordings refute.
	AlbumContradictory AlbumOutcome = "contradictory"
)

// AlbumDecision is album matching's answer: Best is set only when Outcome is identified.
type AlbumDecision struct {
	Outcome AlbumOutcome
	Best    *ReleaseScore
	// Scores is every release scored, accepted first, best first.
	Scores []ReleaseScore
}

// DecideAlbum scores every candidate release against the folder and decides. A second copy of a track is no track
// of the folder's: it is left out of the scoring and takes its original's place.
func DecideAlbum(locals []LocalTrack, candidates []AlbumCandidate) AlbumDecision {
	copies := repeatedTracks(locals)
	if len(copies) == 0 {
		return decideAlbum(locals, candidates)
	}
	var originals []LocalTrack
	at := make([]int, len(locals))
	for index, local := range locals {
		if _, copied := copies[index]; !copied {
			at[index] = len(originals)
			originals = append(originals, local)
		}
	}
	decision := decideAlbum(originals, candidates)
	for i, score := range decision.Scores {
		tracks := make([]*ReleaseTrack, len(locals))
		for index := range locals {
			original, copied := copies[index]
			if !copied {
				original = index
			}
			if at[original] < len(score.Tracks) {
				tracks[index] = score.Tracks[at[original]]
			}
		}
		decision.Scores[i].Tracks = tracks
	}
	return decision
}

func decideAlbum(locals []LocalTrack, candidates []AlbumCandidate) AlbumDecision {
	if len(candidates) == 0 || len(locals) == 0 {
		return AlbumDecision{Outcome: AlbumNoCandidate}
	}
	locals = withoutCollidingDiscs(locals)
	scores := make([]ReleaseScore, len(candidates))
	fits := make(map[string]tracklistFit)
	facts := factsOf(locals)
	for i, candidate := range candidates {
		scores[i] = scoreRelease(locals, facts, candidate, fits)
	}
	slices.SortStableFunc(scores, func(a, b ReleaseScore) int { return compareScores(a, b, len(locals)) })
	decision := AlbumDecision{Scores: scores}

	best := scores[0]
	if !best.Accepted {
		decision.Outcome = AlbumInsufficientEvidence
		if slices.ContainsFunc(scores, func(s ReleaseScore) bool { return s.Contradicted }) {
			decision.Outcome = AlbumContradictory
		}
		return decision
	}
	// The release the files name beats one they do not, however much its type is preferred: a
	// "50th Anniversary Remix" tag is not the 1969 original (Rehekan, the main library, 2026-09-28).
	if !namesRelease(locals, best) {
		if pick := namedAlbum(locals, scores, math.Inf(1)); pick > 0 {
			chosen := scores[pick]
			copy(scores[1:pick+1], scores[:pick])
			scores[0] = chosen
			best = chosen
		}
	}
	runnerUp := slices.IndexFunc(scores, func(s ReleaseScore) bool {
		return s.Accepted && s.Candidate.ReleaseGroup.MBID != best.Candidate.ReleaseGroup.MBID
	})
	// Inside the margin an official release still beats a rival MusicBrainz only knows as a promo or bootleg.
	officialOverUnofficial := best.Candidate.Release.Status == "official" &&
		runnerUp >= 0 && scores[runnerUp].Candidate.Release.Status != "official"
	if runnerUp >= 0 && scores[runnerUp].Distance-best.Distance < winnerMargin && !officialOverUnofficial &&
		!onlyCompleteFit(scores, len(locals)) && !rivalsAreTheSameMusic(scores) &&
		!onlyPerfectFit(best, scores[runnerUp]) {
		pick := siblingsAlbumWithinMargin(scores)
		if pick < 0 {
			pick = barcodeAlbumWithinMargin(scores)
		}
		if pick < 0 {
			pick = namedAlbumWithinMargin(locals, scores)
		}
		if pick < 0 {
			decision.Outcome = AlbumAmbiguous
			return decision
		}
		chosen := scores[pick]
		copy(scores[1:pick+1], scores[:pick])
		scores[0] = chosen
	}
	decision.Outcome = AlbumIdentified
	decision.Best = &decision.Scores[0]
	return decision
}

// settled is a decision that identified the album or put it to the user; anything else may yet split.
func (d AlbumDecision) settled() bool {
	return d.Outcome == AlbumIdentified || d.Outcome == AlbumAmbiguous
}

// folderFacts is what the files claim as a whole, read once per decision rather than once per candidate: cleaning the
// album tag parses it as a release name, and a popular album is pressed a hundred times.
type folderFacts struct {
	artist, album Claim
	folderAlbum   string
	// albumTitles are the titles the files give their album: the tag, the tag cleaned, the folder's.
	albumTitles        []string
	year, originalYear int
	// barcode is the folder's barcode as barcodeKey writes it, trackTotal the track count its files agree on.
	barcode    string
	trackTotal int
}

func factsOf(locals []LocalTrack) folderFacts {
	facts := folderFacts{
		artist:       consensusClaim(locals, func(t LocalTrack) Claim { return t.Artist }),
		album:        consensusClaim(locals, func(t LocalTrack) Claim { return t.Album }),
		folderAlbum:  folderAlbum(locals),
		year:         consensusYear(locals, func(t LocalTrack) int { return t.Year }),
		originalYear: consensusYear(locals, func(t LocalTrack) int { return t.OriginalYear }),
		barcode:      barcodeKey(consensusString(locals, func(t LocalTrack) string { return t.Barcode })),
		trackTotal:   consensusTrackTotal(locals),
	}
	facts.albumTitles = []string{facts.album.Value, cleanAlbumTag(facts.album.Value), facts.folderAlbum}
	return facts
}

// folderAlbum is the album the folder names, empty when no file's path gave one.
func folderAlbum(locals []LocalTrack) string {
	for _, local := range locals {
		if local.FolderAlbum != "" {
			return local.FolderAlbum
		}
	}
	return ""
}

// withoutCollidingDiscs drops every disc claim once at least half the files share their disc
// and track with a different song: NETA' three-disc "Rook" is tagged disc 3 throughout. Copies
// of one song collide too, and prove only duplicates ("Hazorihelo the Mahopep", the main library).
func withoutCollidingDiscs(locals []LocalTrack) []LocalTrack {
	titles := make(map[[2]int][]string, len(locals))
	for _, local := range locals {
		if local.Disc > 0 && local.Track > 0 {
			key := [2]int{local.Disc, local.Track}
			titles[key] = append(titles[key], strings.ToLower(strings.TrimSpace(local.Title.Value)))
		}
	}
	colliding := 0
	for _, shared := range titles {
		if slices.ContainsFunc(shared, func(title string) bool { return title != shared[0] }) {
			colliding += len(shared)
		}
	}
	if colliding == 0 || 2*colliding < len(locals) {
		return locals
	}
	cleared := slices.Clone(locals)
	for i := range cleared {
		cleared[i].Disc = 0
	}
	return cleared
}

// siblingsAlbumWithinMargin is the accepted release, inside the margin, of the album the folder's
// identified files agree on: their embedded ids outweigh a close tracklist rival -- one untagged
// remix beside seven tagged ones (Hazi Tufa's "Pakidoviv", the main library). -1 when none.
func siblingsAlbumWithinMargin(scores []ReleaseScore) int {
	return slices.IndexFunc(scores, func(score ReleaseScore) bool {
		return score.Accepted && (score.Candidate.Recall == RecallSibling || score.Candidate.Recall == RecallGrabbed) && score.Distance-scores[0].Distance < winnerMargin
	})
}

// barcodeAlbumWithinMargin is siblingsAlbumWithinMargin for a release recalled by the folder's barcode. A barcode is
// not proof, so it only breaks a tie inside the margin and is never exempt from the acceptance threshold.
func barcodeAlbumWithinMargin(scores []ReleaseScore) int {
	return slices.IndexFunc(scores, func(score ReleaseScore) bool {
		return score.Accepted && score.Candidate.Recall == RecallBarcode && score.Distance-scores[0].Distance < winnerMargin
	})
}

// namedAlbumWithinMargin is the accepted release, inside the margin, of the one release group the
// files' album tag or folder names exactly; -1 when none or several are ("Budof & Kata to Mifed").
func namedAlbumWithinMargin(locals []LocalTrack, scores []ReleaseScore) int {
	return namedAlbum(locals, scores, winnerMargin)
}

// namedAlbum is namedAlbumWithinMargin for any margin.
func namedAlbum(locals []LocalTrack, scores []ReleaseScore, margin float64) int {
	pick, named := -1, ""
	for i, score := range scores {
		if !score.Accepted || score.Distance-scores[0].Distance >= margin || !namesRelease(locals, score) {
			continue
		}
		group := score.Candidate.ReleaseGroup.MBID
		switch {
		case pick < 0:
			pick, named = i, group
		case group != named:
			return -1
		}
	}
	return pick
}

// namesRelease is a release whose title the files' album tag gives exactly as written, or, untagged,
// their folder: cleaning "LESA: Ebb." to "Ebb." named the 1993 original too (Safav Jam, 2026-09-28).
func namesRelease(locals []LocalTrack, score ReleaseScore) bool {
	name := folderAlbum(locals)
	if album := consensusClaim(locals, func(t LocalTrack) Claim { return t.Album }); album.present() {
		name = album.Value
	}
	if name == "" {
		return false
	}
	candidate := score.Candidate
	return min(match.EditPenalty(name, candidate.Release.Title), match.EditPenalty(name, candidate.ReleaseGroup.Title)) <= distanceEpsilon
}

// onlyPerfectFit is a best release every claim agrees with against a rival some claim contradicts:
// "Dacapa Hivop Pibazi's Mepukafamo" at 0.000 against "Mepukafamo" at 0.042 is no coin flip.
func onlyPerfectFit(best, runnerUp ReleaseScore) bool {
	return best.Distance <= distanceEpsilon && runnerUp.Distance > distanceEpsilon
}

// onlyCompleteFit is the best release filled exactly by the folder while no rival group inside the
// margin is: 12 files are the 12-track album, not 12 of a 26-track compilation of the same name.
func onlyCompleteFit(scores []ReleaseScore, localCount int) bool {
	complete := func(score ReleaseScore) bool {
		return score.Mapped == localCount && trackCount(score.Candidate.Release) == localCount
	}
	best := scores[0]
	if !complete(best) {
		return false
	}
	return !slices.ContainsFunc(scores[1:], func(score ReleaseScore) bool {
		return score.Accepted && score.Distance-best.Distance < winnerMargin &&
			score.Candidate.ReleaseGroup.MBID != best.Candidate.ReleaseGroup.MBID && complete(score)
	})
}

// rivalsAreTheSameMusic is every close rival group holding the best's tracklist: as many tracks,
// every file on the same recording. One album catalogued twice is no choice to put to anyone.
func rivalsAreTheSameMusic(scores []ReleaseScore) bool {
	best := scores[0]
	return !slices.ContainsFunc(scores[1:], func(rival ReleaseScore) bool {
		return rival.Accepted && rival.Distance-best.Distance < winnerMargin &&
			rival.Candidate.ReleaseGroup.MBID != best.Candidate.ReleaseGroup.MBID && !sameRecordings(best, rival)
	})
}

// sameRecordings is two releases of equal length pairing every file with the same recording.
func sameRecordings(a, b ReleaseScore) bool {
	if trackCount(a.Candidate.Release) != trackCount(b.Candidate.Release) {
		return false
	}
	for i, track := range a.Tracks {
		other := b.Tracks[i]
		if track == nil || other == nil || track.RecordingMBID == "" || track.RecordingMBID != other.RecordingMBID {
			return false
		}
	}
	return true
}

// compareScores orders accepted first, then distance, then among equally fitting editions:
// official, track count closest to the folder, earliest date, MBID.
func compareScores(a, b ReleaseScore, localCount int) int {
	if a.Accepted != b.Accepted {
		if a.Accepted {
			return -1
		}
		return 1
	}
	if math.Abs(a.Distance-b.Distance) > distanceEpsilon {
		return cmp.Compare(a.Distance, b.Distance)
	}
	aOfficial, bOfficial := a.Candidate.Release.Status == "official", b.Candidate.Release.Status == "official"
	if aOfficial != bOfficial {
		if aOfficial {
			return -1
		}
		return 1
	}
	aGap, bGap := abs(trackCount(a.Candidate.Release)-localCount), abs(trackCount(b.Candidate.Release)-localCount)
	if aGap != bGap {
		return cmp.Compare(aGap, bGap)
	}
	if aDate, bDate := a.Candidate.Release.Date, b.Candidate.Release.Date; aDate != bDate {
		switch {
		case aDate == "":
			return 1
		case bDate == "":
			return -1
		}
		return cmp.Compare(aDate, bDate)
	}
	return cmp.Compare(a.Candidate.Release.MBID, b.Candidate.Release.MBID)
}

// yearOf reads the year from a partial date such as "2017-10-13".
func yearOf(date string) int {
	if len(date) < 4 {
		return 0
	}
	year := 0
	for _, r := range date[:4] {
		if r < '0' || r > '9' {
			return 0
		}
		year = year*10 + int(r-'0')
	}
	return year
}
