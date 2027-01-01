package works

import (
	"context"
	"fmt"
	"time"

	"github.com/makearr/Solarr/internal/acquiring/indexer"
	"github.com/makearr/Solarr/internal/acquiring/judge"
	"github.com/makearr/Solarr/internal/acquiring/plan"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/statistics"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/identify/blockrules"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/score"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// ErrNotSearchable reports an item a media type does not search: not the one wanted item of a work it knows.
var ErrNotSearchable = media.Refusal("works: search: the item is not one the media type searches")

// Spec is a media type's part of a search: what an item wants (W is the type's own account of it), the queries that
// look for it, and what a release is to it. The judging, the library's rules and the upgrade rule are the same for all.
type Spec[W any] interface {
	// Wanted reads what the item wants, narrowed to one part (zero is whatever it lacks); needed is false when it
	// wants nothing now. ErrNotSearchable for an item the type does not search.
	Wanted(ctx context.Context, item librarydb.DesiredItem, part int, now time.Time) (wanted W, needed bool, err error)
	// Queries are the tiers of the search: each is asked only when the one before found nothing that is wanted.
	Queries(wanted W) [][]judge.Query
	// Owned are the facts of the files an upgrade would replace, by part (0 for a work without parts); nil when the
	// search fills a gap.
	Owned(wanted W) map[int]score.Facts
	// Names are every name the wanted item goes by; nothing a block list holds counts where one of these says it.
	Names(wanted W) []string
	// Read is what one release is to the item; false when it is none of what is wanted.
	Read(wanted W, raw indexer.RawItem, conn judge.Conn, now time.Time) (Release, bool)
}

// FuzzySpec is a Spec that can read a release by the second comparison, for a search that found nothing eligible.
type FuzzySpec[W any] interface {
	// ReadFuzzy is Read for a name the first comparison did not take; why says what made it one.
	ReadFuzzy(wanted W, raw indexer.RawItem, conn judge.Conn, now time.Time) (release Release, why string, ok bool)
	// WiderNames are the titles worth asking the indexers again with, beyond what Queries asked.
	WiderNames(wanted W) []string
}

// Release is one release as a media type reads it.
type Release struct {
	// Facts are what its name claims, standing in for the file until it arrives (ADR-39).
	Facts        score.Facts
	ReleaseGroup string
	// Revision is 2 and up for a PROPER, REPACK or v2; 0 or 1 for a first release.
	Revision int
	// Parts are the wanted parts it holds; nil is the whole work, part 0.
	Parts []int
	// Held is how many parts it holds in all, wanted or not: a season pack holds the season.
	Held int
	// Share is how much of what is wanted it holds, 0 to 1; zero is all of it.
	Share float64
	// Plausible, when set, rejects the release in its decision when it cannot be what its name claims.
	Plausible func(*model.Decision)
}

// Deps are the stores and settings every media type's search is built over.
type Deps struct {
	Desired    library.Desired
	Candidates statistics.Candidates
	Settings   *settings.Cache
	Clock      clock.Clock
	Blocklist  *library.BlocklistStore
	// Sightings, when set, remember what RSS showed for "fresh" (ADR-55).
	Sightings *library.Sightings
	// ReleaseFilters, when set, hold every release against the required, denied and preferred words and groups of the work.
	ReleaseFilters *library.ReleaseFilters
	// IndexerDeadline bounds each tier's fan-out; zero is judge.GroupDeadline.
	IndexerDeadline time.Duration
}

// Search is the candidate pipeline over one wanted item at a time, a media type's Spec saying what is wanted.
type Search[W any] struct {
	Deps
	// Name prefixes errors ("movie").
	Name string
	Spec Spec[W]
}

// SearchItem searches what one item is missing.
func (s Search[W]) SearchItem(ctx context.Context, itemID int64, conns []judge.Conn, at time.Time) (judge.Result, error) {
	return s.SearchPart(ctx, itemID, 0, conns, at)
}

// SearchPart searches one item: tiers widen until one finds a release of something wanted, and every release that is
// one is judged and recorded (a REJECT or DEFER is a finding, not silence). part narrows it to one part; zero searches
// what the item is missing.
func (s Search[W]) SearchPart(ctx context.Context, itemID int64, part int, conns []judge.Conn, at time.Time) (judge.Result, error) {
	item, err := s.Desired.Get(ctx, itemID)
	if err != nil {
		return judge.Result{}, fmt.Errorf("%s: search item %d: %w", s.Name, itemID, err)
	}
	wanted, needed, err := s.Spec.Wanted(ctx, item, part, s.Clock.Now())
	if err != nil {
		return judge.Result{}, err
	}
	if !needed {
		return judge.Result{}, s.recordSearched(ctx, itemID, at, nil)
	}
	measure, err := s.yardstick(ctx, item, wanted)
	if err != nil {
		return judge.Result{}, fmt.Errorf("%s: search item %d: %w", s.Name, itemID, err)
	}
	pipeline := s.pipeline()
	if fuzzy, ok := s.Spec.(FuzzySpec[W]); ok && settings.GetLibrary(s.Settings.Snapshot(), item.CategoryID, settings.FuzzySearchKey) {
		queries := s.Spec.Queries(wanted)
		pipeline.Fallback = &judge.Fallback{
			Queries: WiderQueries(fuzzy.WiderNames(wanted), queries),
			Evaluate: func(raws []indexer.RawItem, conn judge.Conn) []judge.Find {
				return measure.judged(raws, conn, func(raw indexer.RawItem) (Release, string, bool) {
					if _, taken := s.Spec.Read(wanted, raw, conn, measure.now); taken {
						return Release{}, "", false
					}
					return fuzzy.ReadFuzzy(wanted, raw, conn, measure.now)
				})
			},
		}
	}
	result, err := pipeline.Search(ctx, itemID, conns, s.Spec.Queries(wanted), measure.evaluate, at)
	if err != nil {
		return result, fmt.Errorf("%s: search item %d: %w", s.Name, itemID, err)
	}
	return result, s.recordSearched(ctx, itemID, at, &result)
}

// firstSeen is the delay profile's lookup of when the candidate store first saw a release; a store that fails knows none.
func (s Search[W]) firstSeen(ctx context.Context) func(int64, []string) map[string]time.Time {
	return func(indexerID int64, guids []string) map[string]time.Time {
		seen, err := s.Candidates.FirstSeen(ctx, indexerID, guids)
		if err != nil {
			return nil
		}
		return seen
	}
}

// recordSearched keeps the item's retry pace for a search that was answered, and brings an unanswered one back soon.
// A nil result is an item that needed no search.
func (s Search[W]) recordSearched(ctx context.Context, itemID int64, at time.Time, result *judge.Result) error {
	var err error
	if result == nil || result.Answered > 0 {
		err = s.Desired.RecordSearched(ctx, itemID, at.Unix())
	} else {
		err = s.Desired.RecordSearchUnanswered(ctx, itemID, at.Unix(), plan.RetryDelay, plan.UnansweredRetry)
	}
	if err == nil && result != nil {
		err = s.Desired.NoteSearch(ctx, itemID, at.Unix(), result.Note())
	}
	if err != nil {
		return fmt.Errorf("%s: search item %d: %w", s.Name, itemID, err)
	}
	return nil
}

// JudgeFeed judges releases a feed listed against one wanted item, exactly as a search's would be; nothing is searched
// and the item's search record is left alone.
func (s Search[W]) JudgeFeed(ctx context.Context, itemID int64, conn judge.Conn, raws []indexer.RawItem, at time.Time) (judge.Result, error) {
	item, err := s.Desired.Get(ctx, itemID)
	if err != nil {
		return judge.Result{}, err
	}
	wanted, needed, err := s.Spec.Wanted(ctx, item, 0, s.Clock.Now())
	if err != nil || !needed {
		return judge.Result{}, err
	}
	measure, err := s.yardstick(ctx, item, wanted)
	if err != nil {
		return judge.Result{}, err
	}
	return s.pipeline().Feed(ctx, itemID, conn, raws, measure.evaluate, at)
}

func (s Search[W]) pipeline() judge.Pipeline {
	return judge.Pipeline{Candidates: s.Candidates, Desired: s.Desired, Sightings: s.Sightings, Blocklist: s.Blocklist, Deadline: s.IndexerDeadline}
}

// yardstick judges a release against what the item wants and the library's rules.
type yardstick[W any] struct {
	spec           Spec[W]
	wanted         W
	rules          []judge.RankedProfile
	languagePolicy *score.LanguagePolicy
	preferPropers  bool
	delay          judge.ProtocolDelay
	now            time.Time
	// incumbents are the decisions the files an upgrade replaces would get, by part; empty when it fills a gap.
	incumbents map[int]model.Decision
	// ownedFiles are those files' facts, for judging whether each is already on target.
	ownedFiles map[int]score.FileFacts
	// waiting holds an automatic upgrade back; nil when nothing is owned or a person asked.
	waiting  *judge.Waiting
	filters  []judge.ReleaseFilter
	mediaRef string
	// blocks are the block lists as they stood when this search began.
	blocks    *blockrules.Set
	mediaType string
}

func (s Search[W]) yardstick(ctx context.Context, item librarydb.DesiredItem, wanted W) (yardstick[W], error) {
	snapshot := s.Settings.Snapshot()
	rules, err := judge.LibraryProfiles(ctx, s.Desired, snapshot, item.ID, item.CategoryID)
	if err != nil {
		return yardstick[W]{}, err
	}
	owned := s.Spec.Owned(wanted)
	if len(owned) > 0 {
		rules = judge.ForUpgrade(rules)
	}
	languagePolicy, err := judge.LanguagePolicyFor(ctx, s.Desired, snapshot, item.CategoryID, item.ID)
	if err != nil {
		return yardstick[W]{}, err
	}
	built := yardstick[W]{
		spec: s.Spec, wanted: wanted, rules: rules, languagePolicy: languagePolicy,
		preferPropers: judge.PreferPropers(snapshot, item.CategoryID), now: s.Clock.Now(), incumbents: map[int]model.Decision{}, ownedFiles: map[int]score.FileFacts{}, mediaRef: item.MediaRef,
		blocks: snapshot.BlockRules(),
	}
	if s.ReleaseFilters != nil {
		if built.filters, err = judge.WorkFilters(ctx, *s.ReleaseFilters, item.WorkID); err != nil {
			return yardstick[W]{}, err
		}
	}
	if len(owned) > 0 {
		if built.waiting, err = judge.WaitingFor(ctx, s.Desired, snapshot, item.CategoryID, item.ID, built.now); err != nil {
			return yardstick[W]{}, err
		}
	}
	for part, facts := range owned {
		built.incumbents[part] = judge.EvaluateInOrder(rules, facts, built.languagePolicy)
		built.ownedFiles[part] = facts.File
	}
	if category, found := snapshot.Category(item.CategoryID); found {
		built.mediaType = category.MediaType
		built.delay = judge.ProtocolDelay{
			Preferred: category.PreferredProtocol, Window: time.Duration(category.ProtocolDelayMinutes) * time.Minute, Now: built.now,
			FirstSeen: s.firstSeen(ctx),
		}
	}
	return built, nil
}

func (y yardstick[W]) evaluate(raws []indexer.RawItem, conn judge.Conn) []judge.Find {
	return y.judged(raws, conn, func(raw indexer.RawItem) (Release, string, bool) {
		release, ok := y.spec.Read(y.wanted, raw, conn, y.now)
		return release, "", ok
	})
}

func (y yardstick[W]) judged(raws []indexer.RawItem, conn judge.Conn, read func(indexer.RawItem) (Release, string, bool)) []judge.Find {
	var finds []judge.Find
	for _, raw := range raws {
		release, why, ok := read(raw)
		if !ok {
			continue
		}
		release.Facts.Release.Blocked = judge.Blocked(y.blocks, blockrules.Release{
			Title: raw.Title, Group: release.ReleaseGroup, Source: release.Facts.File.Source, MediaType: y.mediaType, Wanted: y.spec.Names(y.wanted),
		}, y.filters, y.mediaRef)
		decision := judge.WithRevision(judge.EvaluateInOrder(y.rules, release.Facts, y.languagePolicy), release.Revision, y.preferPropers)
		decision = judge.ApplyFilters(decision, y.filters, raw.Title, release.ReleaseGroup, y.mediaRef)
		if release.Parts == nil {
			requirePlausibleSize(&decision, release.Facts)
		}
		if release.Plausible != nil && decision.Outcome == model.OutcomeAccept {
			release.Plausible(&decision)
		}
		y.requireUpgrade(&decision, release)
		find := judge.Find{Conn: conn, Raw: raw, ParseConfidence: 1, MatchConfidence: 1, Decision: decision}
		if release.Share > 0 {
			find.Distance, find.MatchConfidence = 1-release.Share, max(0.5, release.Share)
		}
		if why != "" {
			// A looser reading ranks behind an exact one of the same quality, and says why it was taken.
			find.Distance, find.MatchConfidence = max(find.Distance, fuzzyDistance), min(find.MatchConfidence, 1-fuzzyDistance)
			find.Decision.Components = append(find.Decision.Components, model.ScoreComponent{Rule: "fuzzy-match", Label: "Found by the fuzzy search: " + why})
		}
		finds = append(finds, find)
	}
	y.delay.Apply(finds)
	return finds
}

// requireUpgrade rejects an accepted release that does not beat the file of every part it would replace by quality
// (ADR-40: a tie keeps what is owned).
func (y yardstick[W]) requireUpgrade(decision *model.Decision, release Release) {
	if decision.Outcome != model.OutcomeAccept || len(y.incumbents) == 0 {
		return
	}
	parts := release.Parts
	if parts == nil {
		parts = []int{0}
	}
	// A pack mostly of parts that are fine as they are would place a second copy of each.
	if release.Held > 1 && len(parts)*2 < release.Held {
		decision.Outcome = model.OutcomeReject
		decision.Rejections = append(decision.Rejections, model.Rejection{
			Rule: "upgrade", Field: "pack", Wanted: "a pack mostly of episodes below the cutoff", Got: "most of it is already good enough",
		})
		return
	}
	challenger := judge.NewChallenger(y.rules, y.languagePolicy, y.preferPropers, release.Facts, release.Revision)
	wanted := "better than the files you have"
	if release.Parts == nil {
		wanted = "better than the file you have"
	}
	newest, mends, gap := int64(0), true, len(parts) == 0
	for _, part := range parts {
		owned, replacing := y.incumbents[part]
		if !replacing {
			// It brings something not held, which nothing holds back.
			gap = true
			continue
		}
		if !challenger.Beats(owned, y.ownedFiles[part]) {
			decision.Outcome = model.OutcomeReject
			decision.Rejections = append(decision.Rejections, model.Rejection{Rule: "upgrade", Field: "quality", Wanted: wanted, Got: "not better"})
			return
		}
		newest = max(newest, y.ownedFiles[part].AddedAt)
		mends = mends && challenger.Mends(owned, y.ownedFiles[part])
	}
	if !gap {
		y.waiting.Hold(decision, y.now, newest, mends)
	}
}

// WholeItem says an item is the one wanted item of a work without parts; ErrNotSearchable otherwise.
func WholeItem(item librarydb.DesiredItem) error {
	if item.SatisfactionKind != "SET" || item.MediaRef != "" || item.EditionID.Valid {
		return ErrNotSearchable
	}
	return nil
}
