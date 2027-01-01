package music

// Stage 5 candidate pipeline (section 10.1): search every indexer for one wanted album, match, score against the category profile and persist ACCEPT/REJECT/DEFER; dispatch is a later pass.

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/acquiring/dispatch"
	"github.com/makearr/Solarr/internal/acquiring/indexer"
	"github.com/makearr/Solarr/internal/acquiring/judge"
	"github.com/makearr/Solarr/internal/acquiring/plan"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/statistics"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/identify/blockrules"
	"github.com/makearr/Solarr/internal/identify/match"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/parse"
	"github.com/makearr/Solarr/internal/identify/releasename"
	"github.com/makearr/Solarr/internal/identify/score"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// ErrTrackSearchNotSupported is this pass searches only SET (album-level) items; a track search needs its own identity and terms.
var ErrTrackSearchNotSupported = media.Refusal("music: search: only album-level (SET) desired items are supported")

// ErrNoQualityProfile reports a desired item whose profile no longer exists; the shared error, under music's name.
var ErrNoQualityProfile = judge.ErrNoQualityProfile

// maxCandidateMatchDistance is section 10.2's gate, reused from SearchIdentifier's DefaultSearchThresholds (0.3); AmbiguityMargin does not apply because there is one candidate identity.
var maxCandidateMatchDistance = DefaultSearchThresholds.MaxDistance

// maxAliasSearchTerms bounds tier 2's own widening -- a work with many
// recorded alternate titles (rare today; nothing populates work_title yet,
// see Works.AlternateTitles) still only costs a handful of extra searches.
const maxAliasSearchTerms = 5

// candidateSearchResultLimit bounds one indexer's answer to one query, the ceiling SearchIdentifier uses too.
const candidateSearchResultLimit = 20

// IndexerConn is one configured, enabled indexer ready to search: the shared type under music's older name.
type IndexerConn = judge.Conn

// musicFunction is the Newznab function music searches with; an indexer's caps for it sit under this key.
const musicFunction = "music"

// IndexerSearchError is one indexer's failure within a search; the shared type under music's older name.
type IndexerSearchError = judge.IndexerError

// ItemSearchResult is one wanted album's search; the shared result under music's older name.
type ItemSearchResult = judge.Result

// Search is stage 5's own candidate pipeline over one desired item at a
// time (todo: per-category iterates this, see SearchCategory).
type Search struct {
	Works      library.Works
	Desired    library.Desired
	Candidates statistics.Candidates
	Settings   *settings.Cache
	Clock      clock.Clock
	// Blocklist, when set, keeps a blocklisted release out before it is evaluated (section 10.11).
	Blocklist *library.BlocklistStore
	// Sightings, when set, remember what RSS showed for "fresh" (ADR-55).
	Sightings *library.Sightings
	// ReleaseFilters, when set, hold every release against the album's own rules, else its artist's or label's.
	ReleaseFilters *library.ReleaseFilters
	// IndexerDeadline bounds each tier's fan-out; zero is judge.GroupDeadline.
	IndexerDeadline time.Duration
	// VideoReader, when set, lets the search handle video works (music videos, concert films) by their own spec.
	VideoReader library.SeriesReader
}

// SearchTerms are a person's own artist and album for "search with different terms".
type SearchTerms struct {
	Artist string
	Album  string
}

// searchTerms is one t=music query: structured artist/album/year in Extra, or free text in Query.
// Both are sent, as Lidarr does: NZBgeek through Prowlarr answers only the text form (2026-09-25).
type searchTerms struct {
	Query string
	Extra map[string]string
}

// musicTerms is one album's structured query and its text query in every spelling
// searchTextVariants gives; an unknown artist drops the structured one.
func musicTerms(artist, album, year string) []searchTerms {
	var terms []searchTerms
	if artist != "" {
		extra := map[string]string{"artist": artist, "album": album}
		if year != "" {
			extra["year"] = year
		}
		terms = append(terms, searchTerms{Extra: extra})
	}
	words := []string{}
	for _, word := range []string{artist, album, year} {
		if word != "" {
			words = append(words, word)
		}
	}
	for _, text := range searchTextVariants(strings.Join(words, " ")) {
		terms = append(terms, searchTerms{Query: text})
	}
	return terms
}

// queriesFor turns a tier's terms into indexer queries: a structured one is only worth sending to an indexer whose
// caps list the artist parameter (NZBgeek through Prowlarr answers the text form only, 2026-09-29).
func queriesFor(terms []searchTerms) []judge.Query {
	queries := make([]judge.Query, 0, len(terms))
	for _, term := range terms {
		query := judge.Query{Function: musicFunction, Text: term.Query, Extra: term.Extra, Limit: candidateSearchResultLimit}
		if term.Extra != nil {
			query.Needs = []string{"artist"}
		}
		queries = append(queries, query)
	}
	return queries
}

// SearchItem runs the pipeline for one album item: fan out per tier, stop widening at the first tier with a release under the match gate (section 10.2), and persist every match, REJECT and DEFER included.
func (s Search) SearchItem(ctx context.Context, itemID int64, indexers []IndexerConn, at time.Time) (ItemSearchResult, error) {
	return s.SearchItemWithTerms(ctx, itemID, indexers, at, nil)
}

// SearchItemWithTerms is SearchItem searching a person's own terms instead of the work's tiers; a
// release matching them is accepted as matching the work.
func (s Search) SearchItemWithTerms(
	ctx context.Context, itemID int64, indexers []IndexerConn, at time.Time, custom *SearchTerms,
) (ItemSearchResult, error) {
	item, err := s.Desired.Get(ctx, itemID)
	if err != nil {
		return ItemSearchResult{}, fmt.Errorf("music: search item %d: %w", itemID, err)
	}
	if !plan.SearchedOnItsOwn(item.SatisfactionKind) {
		return ItemSearchResult{}, ErrTrackSearchNotSupported
	}
	if video, err := s.videoItem(ctx, item); err != nil {
		return ItemSearchResult{}, fmt.Errorf("music: search item %d: %w", itemID, err)
	} else if video {
		return s.videoSearch().SearchItem(ctx, itemID, indexers, at)
	}

	measure, err := s.yardstickFor(ctx, item)
	if err != nil {
		return ItemSearchResult{}, fmt.Errorf("music: search item %d: %w", itemID, err)
	}
	tiers := buildSearchTiers(measure.artistName, measure.work, measure.aliases)
	if custom != nil {
		tiers = [][]searchTerms{musicTerms(custom.Artist, custom.Album, "")}
		// The typed terms are the identity now; the work's year and ids would judge them against the old name.
		measure.albumTarget.Identity = match.Identity{Title: custom.Album, AlternateTitles: []string{measure.work.CanonicalTitle}}
		measure.target.Identity = match.Identity{
			Title: combinedTitle(custom.Artist, custom.Album), AlternateTitles: []string{measure.target.Title},
		}
		measure.wantedArtist = custom.Artist
	}

	queries := make([][]judge.Query, len(tiers))
	for index, terms := range tiers {
		queries[index] = queriesFor(terms)
	}
	pipeline := s.pipeline()
	if custom == nil && settings.GetLibrary(s.Settings.Snapshot(), item.CategoryID, settings.FuzzySearchKey) {
		pipeline.Fallback = &judge.Fallback{Queries: works.WiderQueries(measure.writtenNames(), queries), Evaluate: measure.evaluateWritten}
	}
	result, err := pipeline.Search(ctx, itemID, indexers, queries, measure.evaluate, at)
	if err != nil {
		return result, fmt.Errorf("music: search item %d: %w", itemID, err)
	}
	if result.Answered > 0 {
		err = s.Desired.RecordSearched(ctx, itemID, at.Unix())
	} else {
		err = s.Desired.RecordSearchUnanswered(ctx, itemID, at.Unix(), plan.RetryDelay, plan.UnansweredRetry)
	}
	if err == nil {
		err = s.Desired.NoteSearch(ctx, itemID, at.Unix(), result.Note())
	}
	if err != nil {
		return result, fmt.Errorf("music: search item %d: %w", itemID, err)
	}
	return result, nil
}

// pipeline is the shared search over this type's stores.
func (s Search) pipeline() judge.Pipeline {
	return judge.Pipeline{Candidates: s.Candidates, Desired: s.Desired, Sightings: s.Sightings, Blocklist: s.Blocklist, Deadline: s.IndexerDeadline}
}

// yardstick is what one album's releases are measured against: who and what it is, and the library's quality rules.
type yardstick struct {
	work                librarydb.Work
	aliases             []string
	artistName          string
	wantedArtist        string
	target, albumTarget match.Candidate
	rules               []judge.RankedProfile
	languagePolicy      *score.LanguagePolicy
	preferPropers       bool
	// incumbent is the worst owned file's decision when the album is below its cutoff: a release must
	// strictly beat it to be an upgrade (ADR-40). Nil otherwise.
	incumbent *model.Decision
	// incumbentFile is the facts of that file, for judging whether it is already on target.
	incumbentFile score.FileFacts
	waiting       *judge.Waiting
	now           time.Time
	// written says releases are read by the second comparison.
	written bool
	// cutoffMet rejects every release, as Lidarr's "existing files meet cutoff": the album wants nothing.
	cutoffMet bool
	// delay is the library's delay profile: the other protocol's releases wait (D16); zero is none.
	delay judge.ProtocolDelay
	// artistAliases are the other names of the wanted artist, a release may be filed under one.
	artistAliases []string
	// filters are the release rules this album is held against.
	filters []judge.ReleaseFilter
	// blocks are the block lists as they stood when this search began.
	blocks   *blockrules.Set
	mediaRef string
	// advisory is the library's preference between an explicit and a clean release.
	advisory settings.Advisory
}

// ErrArtistUnknown reports an album with no credited artist yet (its metadata is still being fetched): a search could not
// tell its releases from another artist's of the same title.
var ErrArtistUnknown = media.Refusal("music: the album has no artist yet")

// yardstickFor builds item's yardstick from its work and its library's settings.
func (s Search) yardstickFor(ctx context.Context, item librarydb.DesiredItem) (yardstick, error) {
	detail, err := s.Works.Detail(ctx, item.WorkID)
	if err != nil {
		return yardstick{}, fmt.Errorf("work detail: %w", err)
	}
	aliases, err := s.Works.AlternateTitles(ctx, item.WorkID)
	if err != nil {
		return yardstick{}, fmt.Errorf("alternate titles: %w", err)
	}
	snapshot := s.Settings.Snapshot()
	rules, err := judge.LibraryProfiles(ctx, s.Desired, snapshot, item.ID, item.CategoryID)
	if err != nil {
		return yardstick{}, err
	}
	artistName := primaryArtistName(detail)
	if artistName == "" {
		return yardstick{}, ErrArtistUnknown
	}
	var delay judge.ProtocolDelay
	var advisory settings.Advisory
	if category, found := snapshot.Category(item.CategoryID); found {
		advisory = category.PreferAdvisory
		delay = judge.ProtocolDelay{
			Preferred: category.PreferredProtocol, Window: time.Duration(category.ProtocolDelayMinutes) * time.Minute, Now: s.Clock.Now(),
			FirstSeen: func(indexerID int64, guids []string) map[string]time.Time {
				seen, err := s.Candidates.FirstSeen(ctx, indexerID, guids)
				if err != nil {
					return nil
				}
				return seen
			},
		}
	}
	target := targetIdentity(detail, item, artistName, aliases)
	albumTarget := target
	albumTarget.Title = detail.Work.CanonicalTitle
	languagePolicy, err := judge.LanguagePolicyFor(ctx, s.Desired, snapshot, item.CategoryID, item.ID)
	if err != nil {
		return yardstick{}, err
	}
	built := yardstick{
		work: detail.Work, aliases: aliases, artistName: artistName, wantedArtist: artistName,
		target: target, albumTarget: albumTarget, rules: rules,
		languagePolicy: languagePolicy, preferPropers: judge.PreferPropers(snapshot, item.CategoryID), delay: delay, advisory: advisory,
		blocks: snapshot.BlockRules(), mediaRef: item.MediaRef,
	}
	for _, credit := range detail.Credits {
		if credit.Role == CreditRoleArtist {
			if built.artistAliases, err = s.Works.PersonAliases(ctx, credit.PersonID); err != nil {
				return yardstick{}, err
			}
			break
		}
	}
	if s.ReleaseFilters != nil {
		if built.filters, err = judge.WorkFilters(ctx, *s.ReleaseFilters, item.WorkID); err != nil {
			return yardstick{}, err
		}
	}
	built.cutoffMet = item.State == ItemStateComplete
	if item.State == ItemStateUpgradable {
		built.rules = judge.ForUpgrade(built.rules)
		if built.incumbent, built.incumbentFile, err = s.incumbentFor(ctx, item.WorkID, built); err != nil {
			return yardstick{}, err
		}
		built.now = s.Clock.Now()
		if built.waiting, err = judge.WaitingFor(ctx, s.Desired, snapshot, item.CategoryID, item.ID, built.now); err != nil {
			return yardstick{}, err
		}
	}
	return built, nil
}

// incumbentFor is the worst of the album's measured files, judged by the library's own profiles.
func (s Search) incumbentFor(ctx context.Context, workID int64, j yardstick) (*model.Decision, score.FileFacts, error) {
	files, err := s.Desired.MeasuredFiles(ctx, workID)
	if err != nil {
		return nil, score.FileFacts{}, err
	}
	var worst *model.Decision
	var worstFile score.FileFacts
	for _, file := range files {
		if !file.Measured {
			continue
		}
		facts := measuredFacts(file)
		decision := judge.EvaluateInOrder(j.rules, facts, j.languagePolicy)
		if worst == nil || judge.StrictlyBetter(*worst, decision) {
			worst, worstFile = &decision, facts.File
		}
	}
	return worst, worstFile, nil
}

func (j yardstick) evaluate(raws []indexer.RawItem, conn IndexerConn) []judge.Find {
	return j.weighed(j.judged(raws, conn))
}

// writtenNames are what the second attempt asks for: the artist with each of the album's titles.
func (j yardstick) writtenNames() []string {
	var names []string
	for _, title := range append([]string{j.albumTarget.Title}, j.albumTarget.AlternateTitles...) {
		names = append(names, j.wantedArtist+" "+title)
	}
	return names
}

// evaluateWritten is evaluate for releases the first reading did not take and that write the album's title differently.
func (j yardstick) evaluateWritten(raws []indexer.RawItem, conn IndexerConn) []judge.Find {
	var left []indexer.RawItem
	for _, raw := range raws {
		if len(j.judged([]indexer.RawItem{raw}, conn)) == 0 {
			left = append(left, raw)
		}
	}
	reading := j
	reading.written = true
	finds := reading.judged(left, conn)
	for index := range finds {
		finds[index].Decision.Components = append(finds[index].Decision.Components,
			model.ScoreComponent{Rule: "fuzzy-match", Label: "Found by the fuzzy search: same words written differently"})
	}
	return j.weighed(finds)
}

func (j yardstick) weighed(finds []judge.Find) []judge.Find {
	// After the upgrade check: a preferred word ranks releases, and no owned file could match it.
	for index := range finds {
		find := &finds[index]
		find.Decision = judge.ApplyFilters(find.Decision, j.filters, find.Raw.Title, parse.Parse(find.Raw.Title).Attributes.ReleaseGroup, "")
		marked := releaseAdvisory(find.Raw.Title, j.wantedArtist, j.albumTarget.Title)
		find.Decision = withAdvisoryPreference(find.Decision, j.advisory, marked)
	}
	return finds
}

func (j yardstick) judged(raws []indexer.RawItem, conn IndexerConn) []judge.Find {
	finds := readRawItems(j.written, raws, conn, j.target, j.albumTarget, j.wantedArtist, j.artistAliases, j.rules, j.languagePolicy, j.preferPropers, j.blockedIn)
	j.delay.Apply(finds)
	if j.cutoffMet {
		for index := range finds {
			decision := &finds[index].Decision
			if decision.Outcome == model.OutcomeAccept {
				decision.Outcome = model.OutcomeReject
				decision.Rejections = append(decision.Rejections, model.Rejection{
					Rule: "upgrade", Field: "quality", Wanted: "files below the cutoff", Got: "the files you have meet it",
				})
			}
		}
		return finds
	}
	if j.incumbent == nil {
		return finds
	}
	for index := range finds {
		decision := &finds[index].Decision
		if decision.Outcome != model.OutcomeAccept {
			continue
		}
		facts := factsFromRelease(parse.Parse(finds[index].Raw.Title), finds[index].Raw, conn.Impl)
		challenger := judge.NewChallenger(j.rules, j.languagePolicy, j.preferPropers, facts, facts.File.RevisionNumber())
		if !challenger.Beats(*j.incumbent, j.incumbentFile) {
			decision.Outcome = model.OutcomeReject
			decision.Rejections = append(decision.Rejections, model.Rejection{
				Rule: "upgrade", Field: "quality", Wanted: "better than the files you have", Got: "not better",
			})
			continue
		}
		// An UPGRADABLE album is complete, so a release of it only replaces.
		j.waiting.Hold(decision, j.now, 0, challenger.Mends(*j.incumbent, j.incumbentFile))
	}
	return finds
}

// JudgeFeed judges releases an RSS sync found against one wanted album, exactly as a search's
// would be; nothing is searched, and the album's search record is left alone.
func (s Search) JudgeFeed(
	ctx context.Context, itemID int64, conn IndexerConn, raws []indexer.RawItem, at time.Time,
) (ItemSearchResult, error) {
	item, err := s.Desired.Get(ctx, itemID)
	if err != nil {
		return ItemSearchResult{}, fmt.Errorf("music: judge feed for item %d: %w", itemID, err)
	}
	if !plan.SearchedOnItsOwn(item.SatisfactionKind) {
		return ItemSearchResult{}, ErrTrackSearchNotSupported
	}
	if video, err := s.videoItem(ctx, item); err != nil {
		return ItemSearchResult{}, fmt.Errorf("music: judge feed for item %d: %w", itemID, err)
	} else if video {
		return s.videoSearch().JudgeFeed(ctx, itemID, conn, raws, at)
	}
	measure, err := s.yardstickFor(ctx, item)
	if err != nil {
		return ItemSearchResult{}, fmt.Errorf("music: judge feed for item %d: %w", itemID, err)
	}
	result, err := s.pipeline().Feed(ctx, itemID, conn, raws, measure.evaluate, at)
	if err != nil {
		return result, fmt.Errorf("music: judge feed for item %d: %w", itemID, err)
	}
	return result, nil
}

// BlocklistRelease blocklists the release a decision recorded against itemID, permanently and
// as the user's choice (section 10.11: only automatic entries expire).
func (s Search) BlocklistRelease(ctx context.Context, itemID, decisionID int64, at time.Time) error {
	if s.Blocklist == nil {
		return errors.New("music: blocklist is not available")
	}
	details, err := s.Candidates.ListDecisionsForItem(ctx, itemID, dispatch.DecisionLookupLimit)
	if err != nil {
		return fmt.Errorf("music: blocklist release: %w", err)
	}
	for _, detail := range details {
		if detail.Decision.ID != decisionID {
			continue
		}
		indexerID := detail.ReleaseCandidate.IndexerID
		_, err := s.Blocklist.Create(ctx, library.NewBlocklistEntry{
			IndexerID: &indexerID, GUID: detail.ReleaseCandidate.GUID, Title: detail.ReleaseCandidate.Title,
			DesiredItemID: &itemID, Reason: library.BlocklistManual, Source: library.BlocklistSourceUser,
			CreatedAt: at.Unix(),
		})
		return err
	}
	return ErrDecisionNotFound
}

// readRawItems keeps one indexer's releases that are the album; written takes its title only as written differently.
// blockedIn is what of the block lists a release of this album carries.
func (j yardstick) blockedIn(title, group, source string) []model.Block {
	names := slices.Concat([]string{j.wantedArtist, j.albumTarget.Title}, j.artistAliases, j.albumTarget.AlternateTitles)
	return judge.Blocked(j.blocks, blockrules.Release{Title: title, Group: group, Source: source, MediaType: string(MediaType), Wanted: names}, j.filters, "")
}

func readRawItems(
	written bool, raws []indexer.RawItem, conn IndexerConn, target, albumTarget match.Candidate, wantedArtist string,
	artistAliases []string, rules []judge.RankedProfile, languagePolicy *score.LanguagePolicy, preferPropers bool,
	blocked func(title, group, source string) []model.Block,
) []judge.Find {
	var accepted []judge.Find
	for _, raw := range raws {
		parsed := parse.Parse(raw.Title)
		// A name that starts with the wanted artist is split there, whatever dashes the artist's own name holds.
		if rest, found := afterWantedArtist(raw.Title, wantedArtist); found && !strings.EqualFold(parsed.Identity.Artist, wantedArtist) {
			parsed = parse.AlbumText(wantedArtist, rest)
		}
		if !sameArtist(parsed.Identity.Artist, wantedArtist, artistAliases...) || videoRelease(raw.Title) ||
			match.DerivativeRelease(wantedArtist+" "+albumTarget.Title, raw.Title) {
			continue
		}
		// The artist is gated above; comparing "artist - album" whole let the shared artist carry
		// another album of theirs through.
		claimed := match.Claimed{Identity: match.Identity{Title: parsed.Identity.Album, Year: parsed.Identity.Year}}
		against := albumTarget
		if parsed.Identity.Artist == "" || parsed.Identity.Album == "" {
			claimed.Title, against = combinedTitle(parsed.Identity.Artist, parsed.Identity.Album), target
			if rest, found := withoutLeadingArtist(parsed.Identity.Album, wantedArtist); found {
				claimed.Title, against = rest, albumTarget
			} else if parsed.Identity.Album == "" {
				// No album parsed: the artist alone would match every album of theirs, so judge what follows it.
				rest, found := withoutLeadingArtist(raw.Title, wantedArtist)
				if !found || rest == "" {
					continue
				}
				claimed.Title, against = rest, albumTarget
			}
		}
		claimed.Title = strings.TrimRight(trailingBarcodeRe.ReplaceAllString(claimed.Title, ""), " -.")
		if namesAnotherRecord(claimed.Title, wantedArtist, append([]string{albumTarget.Title}, albumTarget.AlternateTitles...)...) {
			continue
		}
		// "Live at Amber Hall 1970": a year the album's own title holds was read as the release's.
		if year := strconv.Itoa(parsed.Identity.Year); parsed.Identity.Year > 0 && strings.Contains(albumTarget.Title, year) && !strings.Contains(claimed.Title, year) {
			claimed.Title, claimed.Year = claimed.Title+" "+year, 0
		}
		distance := match.Compute(claimed, against, nil)
		if written {
			if _, ok := match.WrittenAs(claimed.Title, append([]string{against.Title}, against.AlternateTitles...)); !ok {
				continue
			}
			distance.Total = 0.1
		} else if distance.Total > maxCandidateMatchDistance || albumTitleSimilarity(claimed.Title, against) < minReleaseTitleSimilarity || otherRecord(claimed.Title, against) {
			continue
		}
		// A single or EP named like the wanted album plus words ("We Go Happy" for "We Go") is another record.
		if smallFormat(raw.Title) && match.ExtraDistinctiveWords(albumTarget.Title, claimed.Title) {
			continue
		}

		facts := factsFromRelease(parsed, raw, conn.Impl)
		facts.Release.Blocked = blocked(raw.Title, parsed.Attributes.ReleaseGroup, facts.File.Source)
		decision := judge.WithRevision(judge.EvaluateInOrder(rules, facts, languagePolicy), facts.File.RevisionNumber(), preferPropers)
		accepted = append(accepted, judge.Find{
			Conn: conn, Raw: raw, ParseConfidence: parsed.Confidence, Distance: distance.Total, Decision: decision,
		})
	}
	return accepted
}

// afterWantedArtist cuts the wanted artist and the separator after it off a release name that starts with them:
// "Kay-Zed-The_Grey_Album-CD-FLAC" for the artist "Kay-Zed". Underscores read as spaces; the artist must be followed
// by a dash, so "Artist feat. Other-Title" is another artist's release.
func afterWantedArtist(title, artist string) (string, bool) {
	title = strings.ReplaceAll(title, "_", " ")
	artist = strings.ReplaceAll(artist, "_", " ")
	if artist == "" || len(title) <= len(artist) || !strings.EqualFold(title[:len(artist)], artist) {
		return "", false
	}
	rest := strings.TrimLeft(title[len(artist):], " ")
	if !strings.HasPrefix(rest, "-") {
		return "", false
	}
	rest = strings.TrimLeft(rest, "- ")
	return rest, rest != ""
}

// withoutLeadingArtist cuts the wanted artist off a name the parser could not split
// ("Kavelori2005Remixes"), so the rest is judged as the album alone.
func withoutLeadingArtist(name, artist string) (string, bool) {
	if artist == "" || len(name) <= len(artist) || !strings.EqualFold(name[:len(artist)], artist) {
		return "", false
	}
	return strings.TrimLeft(name[len(artist):], " .-_"), true
}

// videoMarkerRe matches scene tokens only a video release carries; a concert DVD rip was accepted
// for an album by the first automatic search (2026-09-29).
var videoMarkerRe = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(?:dvd-?rip|dvd[r59]|bd-?rip|br-?rip|blu-?ray|web-?dl|web-?rip|hdtv|hdrip|x26[45]|h\.?26[45]|xvid|divx|hevc|(?:480|576|720|1080|2160)[pi])(?:$|[^a-z0-9])`)

// trailingBarcodeRe is a barcode written after the title with dots or spaces; its five digits keep a date from being one.
var trailingBarcodeRe = regexp.MustCompile(`[ .-]+\d{4}(?:[ .]\d+)*[ .]\d{5}(?:[ .]\d+)*$`)

// minReleaseTitleSimilarity drops a release whose album title is another record's: a matching year alone carried
// "Discography" and a single's title under the distance cut-off for a self-titled album (2026-10-21).
const minReleaseTitleSimilarity = 0.75

// albumTitleSimilarity is how alike a claimed title is to the album's title or any of its alternate titles.
func albumTitleSimilarity(claimed string, album match.Candidate) float64 {
	best := match.TitleSimilarity(claimed, album.Title)
	for _, alternate := range album.AlternateTitles {
		best = max(best, match.TitleSimilarity(claimed, alternate))
	}
	return best
}

// otherRecord says the claimed title lacks a word that every name of the album has ("Grey Era" for "Grey").
func otherRecord(claimed string, album match.Candidate) bool {
	names := append([]string{album.Title}, album.AlternateTitles...)
	// A release often leaves a subtitle out.
	for _, name := range names {
		if head, _, found := strings.Cut(name, ":"); found && len(strings.Fields(head)) > 1 {
			names = append(names, head)
		}
	}
	return !slices.ContainsFunc(names, func(name string) bool {
		lacked, _ := match.MissingWords(name, claimed)
		return lacked == 0
	})
}

// smallFormatRe matches the scene tokens of a single or EP.
var smallFormatRe = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(?:single|ep|maxi)(?:$|[^a-z0-9])`)

func smallFormat(title string) bool { return smallFormatRe.MatchString(title) }

// videoRelease reports a release name that is a video, not an album.
func videoRelease(title string) bool { return videoMarkerRe.MatchString(title) }

// maxArtistTypo is the edit distance, as a share of the longer name, under which two whole names are one artist
// (a dropped "The", a punctuation mark an indexer files as a letter).
const maxArtistTypo = 0.3

// sameArtist: a release or album naming no artist passes, as does a compilation; otherwise a name part must match in any searched spelling, the names be a typo apart, or the wanted name be followed by "and the ..."; a shared substring is not a name ("Air" is not "Air Supply").
func sameArtist(released, wanted string, aliases ...string) bool {
	if released == "" || wanted == "" || strings.EqualFold(strings.TrimSpace(wanted), "Various Artists") {
		return true
	}
	// Two writing systems say nothing about each other; the album's title still has to match.
	if match.Incomparable(released, wanted) {
		return true
	}
	for _, name := range append([]string{wanted}, aliases...) {
		if match.EditPenalty(withoutLeadingThe(released), withoutLeadingThe(name)) <= maxArtistTypo {
			return true
		}
	}
	for _, credited := range splitArtists(released) {
		for _, asked := range splitArtists(wanted) {
			if namesTheBandOf(credited, asked) || namesTheBandOf(asked, credited) {
				return true
			}
			for _, spelling := range searchTextVariants(asked) {
				if match.EditPenalty(withoutLeadingThe(credited), withoutLeadingThe(spelling)) == 0 {
					return true
				}
			}
		}
	}
	return false
}

// namesTheBandOf is "Name and the Band" credited for "Name".
func namesTheBandOf(credit, name string) bool {
	return strings.HasPrefix(strings.ToLower(credit), strings.ToLower(name)+" and the ")
}

func withoutLeadingThe(name string) string {
	name = strings.TrimSpace(name)
	if len(name) > 4 && strings.EqualFold(name[:4], "the ") {
		return name[4:]
	}
	return name
}

// targetIdentity builds the claimed-against identity once per search; ExternalIDs are carried although raw results have none until tier 4 (section 10.2).
func targetIdentity(detail library.WorkDetail, item librarydb.DesiredItem, artistName string, aliases []string) match.Candidate {
	identity := match.Identity{
		Title:           combinedTitle(artistName, detail.Work.CanonicalTitle),
		AlternateTitles: aliases,
	}
	if detail.Work.Year.Valid {
		identity.Year = int(detail.Work.Year.Int64)
	}
	if item.RequiredCount.Valid {
		identity.ItemCount = int(item.RequiredCount.Int64)
	}
	for _, external := range detail.ExternalIDs {
		identity.ExternalIDs = append(identity.ExternalIDs, match.ExternalID{
			Provider: external.Provider, ID: external.ExternalID,
		})
	}
	return match.Candidate{ID: strconv.FormatInt(item.WorkID, 10), Identity: identity}
}

// primaryArtistName reads the artist=ord0 credit, falling back to the denormalised sort name for works without one.
func primaryArtistName(detail library.WorkDetail) string {
	if artist, found := firstArtistCredit(detail.Credits); found {
		return artist.PersonName
	}
	return detail.Work.LeadPersonSortName.String
}

// buildSearchTiers is section 10.2's widening for tiers 0-2 (exact, +year, +alias); tier 1 is omitted when the work has no year.
func buildSearchTiers(artistName string, work librarydb.Work, aliases []string) [][]searchTerms {
	tiers := [][]searchTerms{musicTerms(artistName, work.CanonicalTitle, "")}

	if work.Year.Valid {
		tiers = append(tiers, musicTerms(artistName, work.CanonicalTitle, strconv.FormatInt(work.Year.Int64, 10)))
	}

	if len(aliases) > 0 {
		limited := aliases
		if len(limited) > maxAliasSearchTerms {
			limited = limited[:maxAliasSearchTerms]
		}
		var terms []searchTerms
		for _, alias := range limited {
			terms = append(terms, musicTerms(artistName, alias, "")...)
		}
		tiers = append(tiers, terms)
	}

	return tiers
}

// factsFromRelease stands the release's parse in for measured facts (ADR-39), plus its reported size, seeders and protocol.
func factsFromRelease(parsed parse.Result, raw indexer.RawItem, impl string) score.Facts {
	facts := score.Facts{
		Release: score.ReleaseFacts{
			Title: raw.Title, ReleaseGroup: parsed.Attributes.ReleaseGroup,
			Seeders: raw.Seeders, Leechers: raw.Peers, Protocol: judge.ProtocolFor(impl), DownloadVolumeFactor: raw.DownloadVolumeFactor, PeerBytesPerSec: raw.PeerBytesPerSec,
		},
		File: score.FileFacts{
			AudioCodec: parsed.Attributes.Format, Lossless: parsed.Attributes.Lossless,
			Source: parsed.Attributes.Source, ReleaseGroup: parsed.Attributes.ReleaseGroup,
			ProperRepack: parsed.Attributes.ProperRepack,
			Revision:     releasename.ReadRevision(raw.Title, releasename.AudioTokens).Number(),
		},
	}
	if parsed.Attributes.BitrateKbps > 0 {
		facts.File.OverallBitrate = int64(parsed.Attributes.BitrateKbps) * 1000
	}
	// A bare "320" or "V0" with no codec word is LAME MP3; left blank it fits every profile and outranks a stated AAC.
	if facts.File.AudioCodec == "" && !facts.File.Lossless && (parsed.Attributes.BitrateKbps > 0 || parsed.Attributes.VBRPreset != "") {
		facts.File.AudioCodec = "mp3"
		// An M4A holds AAC (or ALAC, which a release calls lossless), never MP3.
		if parsed.Attributes.Container == "m4a" {
			facts.File.AudioCodec = "aac"
		}
	}
	if parsed.Attributes.Edition != "" {
		facts.File.EditionTokens = []string{parsed.Attributes.Edition}
	}
	return facts
}

// NamesAFormat says a release title states what its audio is: a codec, lossless, a bitrate or a VBR preset.
func NamesAFormat(title string) bool {
	facts := factsFromRelease(parse.Parse(title), indexer.RawItem{Title: title}, "")
	return facts.File.AudioCodec != "" || facts.File.Lossless || facts.File.OverallBitrate > 0
}
