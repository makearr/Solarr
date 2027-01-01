package judge

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/makearr/Solarr/internal/acquiring/indexer"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/statistics"
	"github.com/makearr/Solarr/internal/identify/model"
)

// GroupDeadline bounds one tier's fan-out to every indexer (ADR-37's default), whatever each indexer's own timeout.
const GroupDeadline = 20 * time.Second

// IndexerError is one indexer's failure within a search; partial results are normal, not an error (ADR-37).
type IndexerError struct {
	IndexerID   int64
	IndexerName string
	Error       string
	// TooSlow means the indexer had not answered when the group deadline passed.
	TooSlow bool
}

// Result is one wanted item's search: which tier found something, every decision recorded, best first, and the
// indexers that failed along the way.
type Result struct {
	// TierUsed is nil when no tier found anything worth recording, which is not a failure.
	TierUsed      *int
	Decisions     []library.DecisionDetail
	IndexerErrors []IndexerError
	// Answered counts the indexer calls that returned a response, an empty one included; zero means nothing was asked of anyone.
	Answered int
}

// Evaluate is a media type's part of a search: which of one indexer's releases are for the wanted item, and how
// each is judged.
type Evaluate func(raws []indexer.RawItem, conn Conn) []Find

// Pipeline is the search every media type shares: ask, drop what is blocklisted, let the type evaluate, record.
type Pipeline struct {
	// Candidates record what was found and decided, in statistics.db: nothing that decides reads them back.
	Candidates statistics.Candidates
	// Desired names the item's library, kept beside each decision.
	Desired library.Desired
	// Sightings, when set, remember when RSS showed a release for an item: what "fresh" reads (ADR-55).
	Sightings *library.Sightings
	// Blocklist, when set, keeps a blocklisted release out before it is evaluated (section 10.11).
	Blocklist *library.BlocklistStore
	// Deadline bounds each tier's fan-out; zero is GroupDeadline.
	Deadline time.Duration
	// Fallback, when set, is the second reading of a search that found nothing eligible.
	Fallback *Fallback
}

// Fallback is what a search does when none of its finds is accepted: the releases already read are read again with
// Evaluate, which answers only those the first reading left out, and Queries are asked if that gives nothing either.
type Fallback struct {
	Queries  []Query
	Evaluate Evaluate
}

// Search widens each indexer through the tiers until it finds a release for the item (AskThroughTiers), then records
// every find at once.
func (p Pipeline) Search(ctx context.Context, itemID int64, conns []Conn, tiers [][]Query, evaluate Evaluate, at time.Time) (Result, error) {
	withheld, err := p.Desired.WithheldIndexers(ctx, itemID)
	if err != nil {
		return Result{}, err
	}
	conns = slices.DeleteFunc(slices.Clone(conns), func(conn Conn) bool { return withheld[conn.ID] })
	result, err := p.search(ctx, itemID, conns, tiers, evaluate, at)
	if err != nil {
		return result, err
	}
	return result, p.logSearch(ctx, itemID, result, at)
}

// logSearch records the search for the found rate; whether it found means a release the library accepts.
func (p Pipeline) logSearch(ctx context.Context, itemID int64, result Result, at time.Time) error {
	item, err := p.Desired.Get(ctx, itemID)
	if err != nil {
		return err
	}
	found := slices.ContainsFunc(result.Decisions, func(detail library.DecisionDetail) bool {
		return detail.Decision.Outcome == string(model.OutcomeAccept)
	})
	return p.Candidates.RecordSearch(ctx, item.CategoryID, itemID, found, at)
}

func (p Pipeline) search(ctx context.Context, itemID int64, conns []Conn, tiers [][]Query, evaluate Evaluate, at time.Time) (Result, error) {
	seen := map[int64][]indexer.RawItem{}
	read := func(reading Evaluate) func(Conn, []indexer.RawItem) ([]Find, error) {
		return func(conn Conn, raws []indexer.RawItem) ([]Find, error) {
			kept, err := p.withoutBlocklisted(ctx, conn.ID, raws, at)
			if err != nil {
				return nil, err
			}
			seen[conn.ID] = append(seen[conn.ID], kept...)
			return reading(kept, conn), nil
		}
	}
	walk, err := AskThroughTiers(ctx, conns, tiers, cmp.Or(p.Deadline, GroupDeadline), read(evaluate))
	if err == nil && p.Fallback != nil && !slices.ContainsFunc(walk.Finds, accepted) {
		err = p.fallBack(ctx, conns, seen, &walk, read(p.Fallback.Evaluate))
	}
	result := Result{TierUsed: walk.TierUsed, IndexerErrors: walk.IndexerErrors, Answered: walk.Answered}
	if err != nil || len(walk.Finds) == 0 {
		return result, err
	}
	result.Decisions, err = p.decide(ctx, itemID, walk.Finds, "search", at)
	return result, err
}

func accepted(find Find) bool { return find.Decision.Outcome == model.OutcomeAccept }

// fallBack adds what the second reading finds: among the releases already listed first, which costs no request, else
// among the answers to its queries.
func (p Pipeline) fallBack(ctx context.Context, conns []Conn, seen map[int64][]indexer.RawItem, walk *TierWalk, read func(Conn, []indexer.RawItem) ([]Find, error)) error {
	before := len(walk.Finds)
	for _, conn := range conns {
		walk.Finds = append(walk.Finds, p.Fallback.Evaluate(seen[conn.ID], conn)...)
	}
	if slices.ContainsFunc(walk.Finds[before:], accepted) || len(p.Fallback.Queries) == 0 {
		return nil
	}
	// An indexer that just failed is not asked again.
	failed := map[int64]bool{}
	for _, broken := range walk.IndexerErrors {
		failed[broken.IndexerID] = true
	}
	conns = slices.DeleteFunc(slices.Clone(conns), func(conn Conn) bool { return failed[conn.ID] })
	wider, err := AskThroughTiers(ctx, conns, [][]Query{p.Fallback.Queries}, cmp.Or(p.Deadline, GroupDeadline), read)
	if err != nil {
		return err
	}
	walk.Finds = append(walk.Finds, wider.Finds...)
	walk.IndexerErrors = append(walk.IndexerErrors, wider.IndexerErrors...)
	walk.Answered += wider.Answered
	return nil
}

// TierWalk is what asking through the tiers found: every indexer's finds in indexer order, the first tier that found
// anything, and the indexers that failed.
type TierWalk struct {
	Finds         []Find
	TierUsed      *int
	IndexerErrors []IndexerError
	// Answered counts the indexer calls that returned a response across the tiers walked.
	Answered int
}

// AskThroughTiers widens each indexer on its own (Sonarr's per-indexer search): a tier asks the indexers still looking
// that can take one of its queries, and each stops at its first tier with a find or a failure.
func AskThroughTiers(
	ctx context.Context, conns []Conn, tiers [][]Query, deadline time.Duration, evaluate func(Conn, []indexer.RawItem) ([]Find, error),
) (TierWalk, error) {
	var walk TierWalk
	found := make([][]Find, len(conns))
	looking := make([]bool, len(conns))
	for index, conn := range conns {
		looking[index] = conn.Unreadable == ""
		if conn.Unreadable != "" {
			walk.IndexerErrors = append(walk.IndexerErrors, IndexerError{IndexerID: conn.ID, IndexerName: conn.Name, Error: conn.Unreadable})
		}
	}
	for tierIndex, queries := range withPlainSpellings(tiers) {
		var asked []int
		for index, conn := range conns {
			if looking[index] && takesAny(conn, queries) {
				asked = append(asked, index)
			}
		}
		if len(asked) == 0 {
			continue
		}
		askedConns := make([]Conn, len(asked))
		for position, index := range asked {
			askedConns[position] = conns[index]
		}
		answers, err := AskEveryIndexer(ctx, askedConns, queries, deadline)
		if err != nil {
			return walk, err
		}
		for position, answer := range answers {
			index, conn := asked[position], askedConns[position]
			if answer.Err != nil {
				walk.IndexerErrors = append(walk.IndexerErrors, IndexerError{
					IndexerID: conn.ID, IndexerName: conn.Name, Error: answer.Err.Error(), TooSlow: answer.TooSlow,
				})
				looking[index] = false
			} else {
				walk.Answered++
			}
			finds, err := evaluate(conn, answer.Raws)
			if err != nil {
				return walk, err
			}
			if len(finds) > 0 {
				found[index], looking[index] = finds, false
				if walk.TierUsed == nil {
					tier := tierIndex
					walk.TierUsed = &tier
				}
			}
		}
	}
	// Merged in indexer order, so a duplicate keeps the best-priority indexer's copy.
	for _, finds := range found {
		walk.Finds = append(walk.Finds, finds...)
	}
	return walk, nil
}

// takesAny reports whether the indexer can take at least one of a tier's queries.
func takesAny(conn Conn, queries []Query) bool {
	for _, query := range queries {
		if len(query.Needs) == 0 || conn.Takes(query.Function, query.Needs) {
			return true
		}
	}
	return false
}

// Feed judges releases an RSS sync read from one indexer, exactly as a search's would be; nothing is asked.
func (p Pipeline) Feed(ctx context.Context, itemID int64, conn Conn, raws []indexer.RawItem, evaluate Evaluate, at time.Time) (Result, error) {
	withheld, err := p.Desired.WithheldIndexers(ctx, itemID)
	if err != nil || withheld[conn.ID] {
		return Result{}, err
	}
	raws, err = p.withoutBlocklisted(ctx, conn.ID, raws, at)
	if err != nil {
		return Result{}, err
	}
	finds := evaluate(raws, conn)
	if len(finds) == 0 {
		return Result{}, nil
	}
	decisions, err := p.decide(ctx, itemID, finds, "rss", at)
	return Result{Decisions: decisions}, err
}

func (p Pipeline) withoutBlocklisted(ctx context.Context, indexerID int64, raws []indexer.RawItem, at time.Time) ([]indexer.RawItem, error) {
	if p.Blocklist == nil {
		return raws, nil
	}
	guids := make([]string, 0, len(raws))
	for _, raw := range raws {
		guids = append(guids, raw.GUID)
	}
	blocked, err := p.Blocklist.BlockedAmong(ctx, indexerID, guids, at.Unix())
	if err != nil {
		return nil, err
	}
	kept := raws[:0:0]
	for _, raw := range raws {
		if !blocked[raw.GUID] {
			kept = append(kept, raw)
		}
	}
	return kept, nil
}

// rejectPassworded turns an indexer's "needs a password" into a hard rejection: the client would only fail on it.
func rejectPassworded(finds []Find) {
	for index := range finds {
		if finds[index].Raw.Passworded && finds[index].Decision.Outcome != model.OutcomeReject {
			finds[index].Decision = rejectBy(finds[index].Decision, "passworded", "not passworded", "passworded")
		}
	}
}

// decide keeps one row per release, ranks them best first and records each decision against itemID.
func (p Pipeline) decide(ctx context.Context, itemID int64, finds []Find, source string, at time.Time) ([]library.DecisionDetail, error) {
	if len(finds) == 0 {
		return nil, nil
	}
	item, err := p.Desired.Get(ctx, itemID)
	if err != nil {
		return nil, fmt.Errorf("persist: %w", err)
	}
	rejectPassworded(finds)
	finds = WithoutCrossIndexerDuplicates(finds)
	SortBestFirst(finds)
	decisions, err := PersistAll(ctx, p.Candidates, p.Sightings, item.ID, item.CategoryID, finds, source, at)
	if err != nil {
		return nil, fmt.Errorf("persist: %w", err)
	}
	return decisions, nil
}
