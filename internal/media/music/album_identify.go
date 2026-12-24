package music

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
	"github.com/makearr/Solarr/internal/platform/parallel"
)

const (
	// albumSearchLimit bounds the artist+album release group search.
	albumSearchLimit = 8
	// recordingSearchLimit bounds each track's recording search.
	recordingSearchLimit = 5
	// recordingSampleLimit tracks are searched when tags are sparse; two when they already recalled enough.
	recordingSampleLimit       = 4
	recordingSampleLimitStrong = 2
	// recordingRecallLimit release groups are kept from recording search, the most-hit first.
	recordingRecallLimit = 5
	// maxAlbumCandidates release groups are scored at most per folder.
	maxAlbumCandidates = 10
)

// Recall names how a release group came to be scored.
const (
	RecallSibling         = "sibling"
	RecallGrabbed         = "grabbed"
	RecallAlbumTags       = "album_tags"
	RecallRecordingSearch = "recording_search"
	RecallBarcode         = "barcode"
	RecallExactID         = "exact_id"
	RecallCatalogue       = "catalogue"
)

// catalogueHeld is the library's releases MusicBrainz lacks; a lookup without them is optional.
type catalogueHeld interface {
	CatalogueAlbums(ctx context.Context, artist string) []string
}

// AlbumLookup is what album identification asks the metadata sources; musicbrainz.Provider implements it.
type AlbumLookup interface {
	Search(ctx context.Context, priority musicbrainz.Priority, artist, title string, limit int) ([]musicbrainz.ReleaseGroupMatch, error)
	SearchRecordings(ctx context.Context, priority musicbrainz.Priority, artist, title string, limit int) ([]musicbrainz.RecordingMatch, error)
	Album(ctx context.Context, priority musicbrainz.Priority, releaseGroupMBID, releaseMBID string) (musicbrainz.ReleaseGroup, musicbrainz.Release, error)
	Releases(ctx context.Context, priority musicbrainz.Priority, releaseGroupMBID string) ([]musicbrainz.Release, error)
	SearchReleases(ctx context.Context, priority musicbrainz.Priority, query musicbrainz.ReleaseQuery, limit int) ([]musicbrainz.ReleaseGroupMatch, error)
	ReleaseGroupOf(ctx context.Context, priority musicbrainz.Priority, releaseMBID string) (string, error)
}

// Seeds are release groups scored whatever else is recalled. Grabbed is the album a download was acquired as, which
// the acquisition alone vouches for; Siblings are the albums the folder's already-identified files name.
type Seeds struct{ Grabbed, Siblings []string }

func (s Seeds) count() int { return len(s.Grabbed) + len(s.Siblings) }

// recalled is one release group to score, and the credit to compare the folder's artist against.
type recalled struct {
	group  musicbrainz.ReleaseGroup
	credit string
	// names are the credited artists' own names, empty when the recall did not say.
	names  string
	recall string
	known  bool
}

// IdentifyAlbum recalls release groups for a folder (seeds: identified siblings'), scores every
// release of each against its files, and decides. An error means every lookup failed.
func IdentifyAlbum(
	ctx context.Context, lookup AlbumLookup, priority musicbrainz.Priority, locals []LocalTrack, seeds Seeds,
) (AlbumDecision, error) {
	if len(locals) == 0 {
		return AlbumDecision{Outcome: AlbumNoCandidate}, nil
	}
	var failures []error
	groups := recallAlbums(ctx, lookup, priority, locals, seeds, &failures)
	calls := len(failures)

	var candidates []AlbumCandidate
	groupOfRelease := make(map[string]string)
	for _, fetched := range fetchGroups(ctx, lookup, priority, groups) {
		calls += fetched.calls
		if fetched.err != nil {
			failures = append(failures, fetched.err)
			continue
		}
		group, releases := fetched.group, fetched.releases
		if earlier, merged := mergedGroup(groupOfRelease, releases); merged {
			calls++
			candidates = keepCurrentGroup(ctx, lookup, priority, candidates, earlier, group, &failures)
			continue
		}
		for _, release := range releases {
			groupOfRelease[release.MBID] = group.group.MBID
			candidates = append(candidates, AlbumCandidate{
				ReleaseGroup: group.group, ArtistCredit: group.credit, ArtistNames: group.names,
				Release: release, Recall: group.recall,
			})
		}
	}
	if len(candidates) == 0 && calls > 0 && len(failures) == calls {
		return AlbumDecision{}, fmt.Errorf("music: identify album: every lookup failed: %w", errors.Join(failures...))
	}
	decision := DecideAlbum(locals, candidates)
	// The album may be the one a source could not be asked about: only an answer from all of them says there is none.
	if outage := outagesOf(failures); outage != nil && !decision.settled() {
		return AlbumDecision{}, fmt.Errorf("music: identify album: not every lookup answered: %w", outage)
	}
	return decision, nil
}

// outagesOf joins the failures that are no answer; a retired id and a kind no source can look up are answers.
func outagesOf(failures []error) error {
	var outages []error
	for _, failure := range failures {
		if !errors.Is(failure, musicbrainz.ErrNotFound) && !errors.Is(failure, musicbrainz.ErrNoCapableSource) {
			outages = append(outages, failure)
		}
	}
	return errors.Join(outages...)
}

// albumFetchConcurrency is how many recalled groups are looked up at once: each lookup waits
// 0.4-1.1s on BrainzMash (measured 2026-09-27), and a searched folder recalls up to ten.
const albumFetchConcurrency = 4

// fetchedGroup is one recalled group with its releases, or the lookup that failed.
type fetchedGroup struct {
	group    recalled
	releases []musicbrainz.Release
	calls    int
	err      error
}

// fetchGroups looks every recalled group up concurrently, answering in recall order so the
// decision stays a function of the evidence alone.
func fetchGroups(
	ctx context.Context, lookup AlbumLookup, priority musicbrainz.Priority, groups []recalled,
) []fetchedGroup {
	fetched := make([]fetchedGroup, len(groups))
	looked := parallel.Do(ctx, len(groups), albumFetchConcurrency, func(ctx context.Context, index int) error {
		fetched[index] = fetchGroup(ctx, lookup, priority, groups[index])
		return nil
	})
	for index, err := range looked {
		if err != nil {
			fetched[index] = fetchedGroup{group: groups[index], err: err}
		}
	}
	return fetched
}

func fetchGroup(ctx context.Context, lookup AlbumLookup, priority musicbrainz.Priority, group recalled) fetchedGroup {
	out := fetchedGroup{group: group}
	if !group.known {
		rg, _, err := lookup.Album(ctx, priority, group.group.MBID, "")
		out.calls++
		if err != nil {
			out.err = err
			return out
		}
		out.group.group, out.group.credit, out.group.names = rg, creditNames(rg.ArtistCredit), artistNames(rg.ArtistCredit)
	}
	out.releases, out.err = lookup.Releases(ctx, priority, out.group.group.MBID)
	out.calls++
	return out
}

// mergedGroup answers the group already recalled with one of these releases: a release has one
// group, so sharing one means a merged group the search index still lists under its old id.
func mergedGroup(groupOfRelease map[string]string, releases []musicbrainz.Release) (string, bool) {
	for _, release := range releases {
		if earlier, found := groupOfRelease[release.MBID]; found {
			return earlier, true
		}
	}
	return "", false
}

// keepCurrentGroup scores a merged group once, under the id a lookup of the later one answers:
// MusicBrainz answers an old id with the group it was merged into.
func keepCurrentGroup(
	ctx context.Context, lookup AlbumLookup, priority musicbrainz.Priority, candidates []AlbumCandidate,
	earlier string, later recalled, failures *[]error,
) []AlbumCandidate {
	current, _, err := lookup.Album(ctx, priority, later.group.MBID, "")
	if err != nil {
		*failures = append(*failures, err)
		return candidates
	}
	if current.MBID != later.group.MBID {
		return candidates
	}
	for i := range candidates {
		if candidates[i].ReleaseGroup.MBID == earlier {
			candidates[i].ReleaseGroup, candidates[i].ArtistCredit = current, creditNames(current.ArtistCredit)
			if names := artistNames(current.ArtistCredit); names != "" {
				candidates[i].ArtistNames = names
			}
		}
	}
	return candidates
}

// recallAlbums gathers release groups in order of evidence: seeds, the album tags, then
// recording search when the tags alone did not recall enough.
func recallAlbums(
	ctx context.Context, lookup AlbumLookup, priority musicbrainz.Priority, locals []LocalTrack, seeds Seeds,
	failures *[]error,
) []recalled {
	var groups []recalled
	seen := make(map[string]bool)
	add := func(group recalled) {
		if group.group.MBID == "" || seen[group.group.MBID] || len(groups) >= maxAlbumCandidates {
			return
		}
		seen[group.group.MBID] = true
		groups = append(groups, group)
	}
	for _, seed := range seeds.Grabbed {
		add(recalled{group: musicbrainz.ReleaseGroup{MBID: seed}, recall: RecallGrabbed})
	}
	for _, seed := range seeds.Siblings {
		add(recalled{group: musicbrainz.ReleaseGroup{MBID: seed}, recall: RecallSibling})
	}
	before := len(groups)
	for _, group := range exactIDRecall(ctx, lookup, priority, locals) {
		add(group)
	}
	// No search finds a release MusicBrainz lacks, so the artist's held ones are scored like any recalled group.
	if held, ok := lookup.(catalogueHeld); ok {
		if artist := consensusClaim(locals, func(t LocalTrack) Claim { return t.Artist }); artist.present() {
			for _, id := range held.CatalogueAlbums(ctx, artist.Value) {
				add(recalled{group: musicbrainz.ReleaseGroup{MBID: id}, recall: RecallCatalogue})
			}
		}
	}
	// What the ids named does not stand in for what the tags should recall.
	exact := len(groups) - before

	artist := consensusClaim(locals, func(t LocalTrack) Claim { return t.Artist })
	album := consensusClaim(locals, func(t LocalTrack) Claim { return t.Album })
	// A compilation's tracks name many artists and the folder none: the album is searched by its title alone.
	artistless := compilationWithoutArtist(locals)
	if artistless {
		artist = Claim{}
	}
	var titles []string
	if (artist.present() || artistless) && album.present() {
		// The raw tag is searched too: "(2008 mix)" is noise to cleanAlbumTag but part of a real title.
		titles = []string{cleanAlbumTag(album.Value)}
		if raw := strings.TrimSpace(album.Value); !strings.EqualFold(raw, titles[0]) {
			titles = append(titles, raw)
		}
	}
	// A malformed tag ("Dee Gees / Sohe Basen - Gus Hogecuru / Live") hides the title the folder
	// names; searched last and never counted as the tags' recall, since a folder name misreads
	// easily ("Mazotuz - The Remixes!" parses as artist "Runaway").
	folder := cleanAlbumTag(folderAlbum(locals))
	searchFolder := (artist.present() || artistless) && folder != "" &&
		!slices.ContainsFunc(titles, func(title string) bool { return strings.EqualFold(title, folder) })

	// The searches go out together, but their answers are merged in the order evidence is ranked in, so the
	// decision does not depend on which answered first.
	queries := slices.Clone(titles)
	if searchFolder {
		queries = append(queries, folder)
	}
	// What is printed on the release names it more exactly than any title; a catalogue number is reused across
	// labels, so it only counts when there is no barcode.
	printed := musicbrainz.ReleaseQuery{Barcode: consensusString(locals, func(t LocalTrack) string { return t.Barcode })}
	if printed.Barcode == "" {
		printed.CatalogNumber = consensusString(locals, func(t LocalTrack) string { return t.CatalogNumber })
	}
	searchPrinted := printed != musicbrainz.ReleaseQuery{}
	answers := make([]albumSearch, len(queries)+1)
	parallel.Do(ctx, len(answers), albumFetchConcurrency, func(ctx context.Context, index int) error {
		if index == len(queries) {
			if searchPrinted {
				answers[index].matches, answers[index].err = lookup.SearchReleases(ctx, priority, printed, albumSearchLimit)
			}
			return nil
		}
		answers[index].matches, answers[index].err = lookup.Search(ctx, priority, artist.Value, queries[index], albumSearchLimit)
		return nil
	})
	addAnswer := func(answer albumSearch, recall string) {
		if answer.err != nil {
			*failures = append(*failures, answer.err)
		}
		for _, found := range answer.matches {
			add(recalled{
				group: found.ReleaseGroup, credit: found.ArtistCredit, names: found.ArtistNames,
				recall: recall, known: true,
			})
		}
	}
	if printed.Barcode != "" {
		addAnswer(answers[len(queries)], RecallBarcode)
	}
	for index := range titles {
		addAnswer(answers[index], RecallAlbumTags)
	}

	if printed.CatalogNumber != "" {
		addAnswer(answers[len(queries)], RecallAlbumTags)
	}

	tagsRecalledEnough := artist.present() && album.present() && len(groups)-seeds.count()-exact >= 2
	if !tagsRecalledEnough {
		sample := recordingSampleLimit
		if artist.present() && album.present() {
			sample = recordingSampleLimitStrong
		}
		for _, group := range recordingRecall(ctx, lookup, priority, locals, artist, sample, failures) {
			add(group)
		}
	}

	if searchFolder {
		addAnswer(answers[len(titles)], RecallAlbumTags)
	}
	return groups
}

// compilationWithoutArtist is true for a folder of at least three files, none with an album-artist tag, whose
// track artists have no value on more than half of them.
func compilationWithoutArtist(locals []LocalTrack) bool {
	if len(locals) < 3 {
		return false
	}
	counts := map[string]int{}
	for _, local := range locals {
		if local.Artist.present() && local.TrackArtist.Value != "" && !strings.EqualFold(local.Artist.Value, local.TrackArtist.Value) {
			return false
		}
		counts[strings.ToLower(strings.TrimSpace(local.Artist.Value))]++
	}
	for _, count := range counts {
		if count*2 > len(locals) {
			return false
		}
	}
	return true
}

// albumSearch is one album search's answer.
type albumSearch struct {
	matches []musicbrainz.ReleaseGroupMatch
	err     error
}

// recordingRecall searches a few tracks' titles and keeps the release groups most of them
// appear on, studio albums before compilations.
func recordingRecall(
	ctx context.Context, lookup AlbumLookup, priority musicbrainz.Priority, locals []LocalTrack, artist Claim,
	sample int, failures *[]error,
) []recalled {
	type tally struct {
		group  musicbrainz.ReleaseGroup
		credit string
		hits   int
		first  int
	}
	tallies := make(map[string]*tally)
	searchArtist := ""
	if artist.present() {
		searchArtist = artist.Value
	}
	var sampled []LocalTrack
	for _, local := range locals {
		if len(sampled) >= sample {
			break
		}
		if local.Title.present() {
			sampled = append(sampled, local)
		}
	}
	answers := make([]recordingSearch, len(sampled))
	parallel.Do(ctx, len(sampled), albumFetchConcurrency, func(ctx context.Context, index int) error {
		answers[index].matches, answers[index].err = lookup.SearchRecordings(ctx, priority, searchArtist, sampled[index].Title.Value, recordingSearchLimit)
		return nil
	})
	for _, answer := range answers {
		if answer.err != nil {
			*failures = append(*failures, answer.err)
			continue
		}
		hitThisTrack := make(map[string]bool)
		for _, found := range answer.matches {
			for _, group := range found.ReleaseGroups {
				if hitThisTrack[group.MBID] {
					continue
				}
				hitThisTrack[group.MBID] = true
				if tallies[group.MBID] == nil {
					tallies[group.MBID] = &tally{group: group, credit: found.ArtistCredit, first: len(tallies)}
				}
				tallies[group.MBID].hits++
			}
		}
	}

	ranked := make([]*tally, 0, len(tallies))
	for _, one := range tallies {
		ranked = append(ranked, one)
	}
	slices.SortFunc(ranked, func(a, b *tally) int {
		return cmp.Or(
			cmp.Compare(b.hits, a.hits),
			cmp.Compare(releaseTypePenalty(a.group), releaseTypePenalty(b.group)),
			cmp.Compare(a.first, b.first),
		)
	})
	groups := make([]recalled, 0, min(len(ranked), recordingRecallLimit))
	for _, one := range ranked[:min(len(ranked), recordingRecallLimit)] {
		// Recording search carries no release group credit, so Album fills it in before scoring.
		groups = append(groups, recalled{group: one.group, credit: one.credit, recall: RecallRecordingSearch})
	}
	return groups
}

// recordingSearch is one track title search's answer.
type recordingSearch struct {
	matches []musicbrainz.RecordingMatch
	err     error
}

func creditNames(credits []musicbrainz.ArtistCredit) string {
	names := make([]string, len(credits))
	for i, credit := range credits {
		names[i] = credit.Name
	}
	return strings.Join(names, " & ")
}

// artistNames joins the credited artists' own names, empty when the source did not give them.
func artistNames(credits []musicbrainz.ArtistCredit) string {
	var names []string
	for _, credit := range credits {
		if credit.ArtistName != "" {
			names = append(names, credit.ArtistName)
		}
	}
	return strings.Join(names, " & ")
}

// albumConfidence: a tracklist fit's likelihood, 0.89 at the accept distance; it reads the gate distance because release type ranks editions and is no evidence against one.
func albumConfidence(score ReleaseScore) float64 {
	return 0.99 - score.GateDistance*0.5
}

// Within keeps an identified album only when it is at least threshold likely right; below it the
// match goes to review like an ambiguous one. The album the folder's tagged files name is exempt:
// their embedded ids already prove it, the fit only places the rest.
func (d AlbumDecision) Within(threshold float64) AlbumDecision {
	if d.Outcome == AlbumIdentified && d.Best != nil && d.Best.Candidate.Recall != RecallSibling && d.Best.Candidate.Recall != RecallGrabbed &&
		albumConfidence(*d.Best) < threshold {
		d.Outcome = AlbumAmbiguous
	}
	return d
}

// maxQueuedAlbumCandidates bounds what the manual queue is shown for one folder.
const maxQueuedAlbumCandidates = 5

// AlbumCandidates is a decision's best release groups, each with the facts its verdict rests on,
// at a confidence that can never win a chain; the chosen one comes first when there is one.
func AlbumCandidates(decision AlbumDecision) []model.Identification {
	var candidates []model.Identification
	seen := make(map[string]bool)
	for _, score := range decision.Scores {
		group := score.Candidate.ReleaseGroup.MBID
		if seen[group] || len(candidates) >= maxQueuedAlbumCandidates {
			continue
		}
		seen[group] = true
		confidence := candidateConfidence * max(0, 1-score.Distance)
		candidates = append(candidates, model.Identification{
			Strategy:   StrategyParse,
			ExternalID: new(albumExternalID(group, confidence)),
			Precedence: model.PrecedenceMatched,
			Confidence: confidence,
			Evidence:   albumEvidence(decision.Outcome, score),
		})
	}
	return candidates
}

// Evidence kinds a candidate carries, shared by every pass so a manual decision reads them alike.
const (
	EvidenceTitle          = "title"
	EvidenceArtist         = "artist"
	EvidenceReleaseType    = "release_type"
	EvidenceTieBreak       = "tie_break"
	EvidenceEdition        = "edition"
	EvidenceEditionTitle   = "edition_title"
	EvidenceEditionDate    = "edition_date"
	EvidenceEditionCountry = "edition_country"
	EvidenceEditionStatus  = "edition_status"
	EvidenceEditionTracks  = "edition_tracks"
	EvidenceFilesMatched   = "files_matched"
	EvidenceFilesSupported = "files_supported"
	EvidenceDistance       = "distance"
	EvidenceAccepted       = "accepted"
	EvidenceContradicted   = "contradicted"
	EvidenceRecall         = "recall"
	EvidenceOutcome        = "outcome"
	EvidenceRecording      = "recording"
)

func albumEvidence(outcome AlbumOutcome, score ReleaseScore) []model.MatchEvidence {
	group, release := score.Candidate.ReleaseGroup, score.Candidate.Release
	releaseType := group.PrimaryType
	for _, secondary := range group.SecondaryTypes {
		releaseType += " + " + secondary
	}
	return append([]model.MatchEvidence{
		{Kind: EvidenceOutcome, Detail: string(outcome)},
		{Kind: EvidenceTitle, Detail: group.Title},
		{Kind: EvidenceArtist, Detail: score.Candidate.ArtistCredit},
		{Kind: EvidenceReleaseType, Detail: releaseType},
		{Kind: EvidenceEdition, Detail: release.MBID},
		{Kind: EvidenceEditionTitle, Detail: release.Title},
		{Kind: EvidenceEditionDate, Detail: release.Date},
		{Kind: EvidenceEditionCountry, Detail: release.Country},
		{Kind: EvidenceEditionStatus, Detail: release.Status},
		{Kind: EvidenceEditionTracks, Detail: strconv.Itoa(trackCount(release))},
		{Kind: EvidenceFilesMatched, Detail: strconv.Itoa(score.Mapped) + "/" + strconv.Itoa(len(score.Tracks))},
		{Kind: EvidenceFilesSupported, Detail: strconv.Itoa(score.Supported)},
		{Kind: EvidenceDistance, Detail: strconv.FormatFloat(score.Distance, 'f', 3, 64)},
		{Kind: EvidenceAccepted, Detail: strconv.FormatBool(score.Accepted)},
		{Kind: EvidenceContradicted, Detail: strconv.FormatBool(score.Contradicted)},
		{Kind: EvidenceRecall, Detail: score.Candidate.Recall},
	}, model.ExternalID{Date: group.FirstReleaseDate}.Evidence()...)
}
