package plan

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// HuntJobType is one automatic search run over the hunt queue (section 9.3, 9.4).
const HuntJobType = jobs.Type("acquire.hunt")

// HuntDefinition runs one hunt at a time; the next scheduled run is its retry.
var HuntDefinition = jobs.Definition{
	Name: "Searching for what is missing", Type: HuntJobType, Pool: jobs.PoolSearch, Mutating: true, MaxAttempts: 1,
}

// Outcome is what searching one item came to, as the hunt needs to know it.
type Outcome int

// The outcomes: a search ran, a download is already on its way, the item is not to be searched,
// its library has no room for a download (ADR-12), or no indexer answered.
const (
	OutcomeSearched Outcome = iota
	OutcomeInFlight
	OutcomeNotWanted
	OutcomeNoRoom
	OutcomeNoAnswer
)

// budgetWindow is section 9.4's window; inFlightRecheck is how soon an item with a download on its way is looked at again.
const (
	budgetWindow    = time.Hour
	inFlightRecheck = time.Hour
)

// HuntConfig is what a HuntJob needs; every field but Logger is required.
type HuntConfig struct {
	Hunt library.Hunt
	// PerHour is the search budget (section 9.4); zero turns automatic searching off.
	PerHour func(ctx context.Context) (int, error)
	// Mode is the order eligible items are taken in; nil is oldest_searched.
	Mode func(ctx context.Context) (library.HuntMode, error)
	// NewReleaseDays is the freshness window that tells a new release from a gap; nil is 7.
	NewReleaseDays func() int
	// Gaps says whether a library's missing items released before the freshness window are searched; nil searches them.
	Gaps func(categoryID int64) bool
	// Interval is how often the hunt runs; each run spends its part of the hourly budget. Nil spends it all at once.
	Interval func() time.Duration
	// Libraries are the libraries searched and their weights; nil searches every library as one, split 2-2-1.
	Libraries func(ctx context.Context) ([]LibraryShare, error)
	// Search searches one item and sends what it finds, re-checking first that it is still wanted.
	Search func(ctx context.Context, itemID int64) (Outcome, error)
	// Lane marks the context a share's searches run under, so outbound requests queue by what the search is for; nil leaves it.
	Lane func(ctx context.Context, share string) context.Context
	// QueuesFull says no download client has room, so nothing a search found could be sent; nil never pauses.
	QueuesFull func(ctx context.Context) (bool, error)
	Clock      clock.Clock
	Logger     *slog.Logger
}

// LibraryShare is a library's weight in each kind of search of a run: its share of the total budget spread over its own
// split of new releases, gaps and upgrades. Only the ratios between all the weights matter.
type LibraryShare struct {
	CategoryID        int64
	New, Gap, Upgrade int64
}

// of is the library's weight in one kind of search.
func (l LibraryShare) of(share string) int64 {
	switch share {
	case ShareNewRelease:
		return l.New
	case ShareGap:
		return l.Gap
	}
	return l.Upgrade
}

// HuntJob searches the most urgent eligible items, within the hourly budget.
type HuntJob struct {
	config HuntConfig
	// running keeps a second Run out while one searches.
	running atomic.Bool
	// mu guards searched and credit only: a run holds it for moments, never across a search.
	mu sync.Mutex
	// searched is each search of the last window; a restart forgets it, costing one window at most.
	searched []spentSearch
	// credit is each library's standing in splitByShare's round robin, per kind of search.
	credit map[creditKey]int64
}

type creditKey struct {
	share      string
	categoryID int64
}

// spentSearch is one search the budget paid for, and which share of it.
type spentSearch struct {
	at    time.Time
	share string
}

// Shares of the budget, as BudgetUse names them.
const (
	ShareNewRelease = "new_release"
	ShareGap        = "gap"
	ShareUpgrade    = "upgrade"
)

// BudgetUse is the hourly search budget as it stands: what the window has spent, by share.
type BudgetUse struct {
	PerHour int
	Spent   map[string]int
}

// Budget answers the searches spent in the last hour; safe beside a running hunt.
func (j *HuntJob) Budget(ctx context.Context) (BudgetUse, error) {
	perHour, err := j.config.PerHour(ctx)
	if err != nil {
		return BudgetUse{}, fmt.Errorf("plan: hunt budget: %w", err)
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	cutoff := j.config.Clock.Now().Add(-budgetWindow)
	use := BudgetUse{PerHour: perHour, Spent: map[string]int{ShareNewRelease: 0, ShareGap: 0, ShareUpgrade: 0}}
	for _, search := range j.searched {
		if search.at.After(cutoff) {
			use.Spent[search.share]++
		}
	}
	return use, nil
}

// NewHuntJob builds the hunt.
func NewHuntJob(config HuntConfig) *HuntJob {
	if config.Logger == nil {
		config.Logger = slog.Default()
	}
	return &HuntJob{config: config}
}

// Run searches as many eligible items as the budget has left this window.
func (j *HuntJob) Run(ctx context.Context, job jobs.Job) error {
	if !j.running.CompareAndSwap(false, true) {
		return nil
	}
	defer j.running.Store(false)
	perHour, err := j.config.PerHour(ctx)
	if err != nil {
		return fmt.Errorf("plan: hunt budget: %w", err)
	}
	now := j.config.Clock.Now()
	left := min(perHour-j.spentSince(now.Add(-budgetWindow)), j.perRun(perHour))
	if left <= 0 {
		return nil
	}
	if full, err := j.queuesFull(ctx); err != nil || full {
		if full {
			j.config.Logger.Info("plan: hunt paused: every download queue is at its limit")
		}
		return err
	}
	libraries := []LibraryShare{{New: 2, Gap: 2, Upgrade: 1}}
	if j.config.Libraries != nil {
		if libraries, err = j.config.Libraries(ctx); err != nil {
			return fmt.Errorf("plan: hunt libraries: %w", err)
		}
	}
	mode := library.HuntOldestSearched
	if j.config.Mode != nil {
		if mode, err = j.config.Mode(ctx); err != nil {
			return fmt.Errorf("plan: hunt mode: %w", err)
		}
	}
	days := 7
	if j.config.NewReleaseDays != nil {
		days = j.config.NewReleaseDays()
	}
	freshFrom := now.Add(-time.Duration(days) * 24 * time.Hour).Unix()
	// Section 9.4: each share gets its part of the budget first, then what one leaves unused goes to the others.
	shares := []share{
		{name: ShareNewRelease, class: ClassMissing, releaseFrom: freshFrom},
		{name: ShareGap, class: ClassMissing, releaseBefore: freshFrom},
		{name: ShareUpgrade, class: ClassUpgrade},
	}
	searched, looked := 0, 0
	// A library with old missing items off has no weight in gaps, so the kinds' budgets follow the libraries that search them.
	libraries = slices.Clone(libraries)
	var split LibraryShare
	for index := range libraries {
		if j.config.Gaps != nil && !j.config.Gaps(libraries[index].CategoryID) {
			libraries[index].Gap = 0
		}
		split.New, split.Gap, split.Upgrade = split.New+libraries[index].New, split.Gap+libraries[index].Gap, split.Upgrade+libraries[index].Upgrade
	}
	total := split.New + split.Gap + split.Upgrade
	if total <= 0 {
		return nil
	}
	// Rounded up for the missing shares, so a budget of one goes to a missing album, not to an upgrade.
	budgets := []int{int((int64(left)*split.New + total - 1) / total), 0, 0}
	budgets[1] = min(int((int64(left)*split.Gap+total-1)/total), left-budgets[0])
	budgets[2] = left - budgets[0] - budgets[1]
	// Each share is split over the libraries by their weights (user, 2026-10-23); a library that runs out of a share's
	// items is left out of that share's later deals.
	exhausted := make([]map[int64]bool, len(shares))
	spend := func(index int, budget int) error {
		if exhausted[index] == nil {
			exhausted[index] = map[int64]bool{}
		}
		open := slices.DeleteFunc(slices.Clone(libraries), func(library LibraryShare) bool {
			return exhausted[index][library.CategoryID] || library.of(shares[index].name) <= 0
		})
		slices.SortStableFunc(open, func(a, b LibraryShare) int {
			return cmp.Compare(b.of(shares[index].name), a.of(shares[index].name))
		})
		parts := j.splitByShare(shares[index].name, budget, open)
		for position, library := range open {
			part := min(parts[position], left-searched)
			if part <= 0 {
				continue
			}
			done, seen, err := j.huntShare(ctx, job, shares[index], library.CategoryID, mode, part, now, looked)
			if err != nil {
				return err
			}
			if done < part {
				exhausted[index][library.CategoryID] = true
			}
			searched, looked = searched+done, looked+seen
		}
		return nil
	}
	for index := range shares {
		if err := spend(index, min(budgets[index], left-searched)); err != nil {
			return err
		}
	}
	// What a share or a library leaves unused goes to the others, split the same way, until nothing more is found.
	for round := 0; searched < left && round <= len(shares)*len(libraries); round++ {
		before, leftOut := searched, exhaustedCount(exhausted)
		for index := range shares {
			if err := spend(index, left-searched); err != nil {
				return err
			}
		}
		// A library found empty this round leaves its part to the others in the next, so that too is progress.
		if searched == before && exhaustedCount(exhausted) == leftOut {
			break
		}
	}
	if looked > 0 {
		j.config.Logger.Info("plan: hunt done", "looked", looked, "searched", searched, "budget_left", left-searched)
	}
	return nil
}

func exhaustedCount(exhausted []map[int64]bool) int {
	count := 0
	for _, libraries := range exhausted {
		count += len(libraries)
	}
	return count
}

func (j *HuntJob) queuesFull(ctx context.Context) (bool, error) {
	if j.config.QueuesFull == nil {
		return false, nil
	}
	full, err := j.config.QueuesFull(ctx)
	if err != nil {
		return false, fmt.Errorf("plan: hunt: download queues: %w", err)
	}
	return full, nil
}

// perRun is one run's part of the hourly budget, rounded up so a small budget still searches.
func (j *HuntJob) perRun(perHour int) int {
	if j.config.Interval == nil {
		return perHour
	}
	interval := j.config.Interval()
	if interval <= 0 || interval >= budgetWindow {
		return perHour
	}
	return int((int64(perHour)*int64(interval) + int64(budgetWindow) - 1) / int64(budgetWindow))
}

// splitByShare deals budget out one search at a time by smooth weighted round robin over the libraries' shares; the
// credits carry over between runs, so even a budget of one per run comes out in proportion over time.
func (j *HuntJob) splitByShare(share string, budget int, libraries []LibraryShare) []int {
	j.mu.Lock()
	defer j.mu.Unlock()
	parts := make([]int, len(libraries))
	var total int64
	for _, library := range libraries {
		total += library.of(share)
	}
	if total == 0 {
		return parts
	}
	if j.credit == nil {
		j.credit = map[creditKey]int64{}
	}
	for range max(budget, 0) {
		best := 0
		for index, library := range libraries {
			j.credit[creditKey{share, library.CategoryID}] += library.of(share)
			if j.credit[creditKey{share, library.CategoryID}] > j.credit[creditKey{share, libraries[best].CategoryID}] {
				best = index
			}
		}
		j.credit[creditKey{share, libraries[best].CategoryID}] -= total
		parts[best]++
	}
	return parts
}

// share is one slice of the queue the budget is split over: a class, and for missing albums the release-date range
// that makes them new releases or gaps.
type share struct {
	name                       string
	class                      string
	releaseFrom, releaseBefore int64
}

// huntShare searches up to budget eligible items of one share in one library (0: all); answers how many searches ran
// and how many items were looked at.
func (j *HuntJob) huntShare(
	ctx context.Context, job jobs.Job, one share, categoryID int64, mode library.HuntMode, budget int, now time.Time, lookedBefore int,
) (searched, looked int, err error) {
	// Every item looked at is postponed past now, so each page is new; the cap guards a failing postpone.
	for searched < budget && looked < 10*budget+100 {
		ids, err := j.config.Hunt.NextToHunt(ctx, library.HuntSelection{
			Class: one.class, Mode: mode, Now: now.Unix(), Limit: int64(budget - searched),
			ReleaseFrom: one.releaseFrom, ReleaseBefore: one.releaseBefore, CategoryID: categoryID,
		})
		if err != nil {
			return searched, looked, err
		}
		if len(ids) == 0 {
			break
		}
		job.Progress.SetTotal(int64(lookedBefore + looked + len(ids)))
		for _, itemID := range ids {
			if err := ctx.Err(); err != nil {
				return searched, looked, err
			}
			// The run's own sends fill the queues too.
			if full, err := j.queuesFull(ctx); err != nil || full {
				return searched, looked, err
			}
			searched += j.huntOne(ctx, itemID, one.name)
			looked++
			job.Progress.Add(1)
		}
	}
	return searched, looked, nil
}

// huntOne searches itemID and keeps the hunt off it until it is worth looking again; answers 1 when a search ran.
func (j *HuntJob) huntOne(ctx context.Context, itemID int64, shareName string) int {
	if j.config.Lane != nil {
		ctx = j.config.Lane(ctx, shareName)
	}
	outcome, err := j.config.Search(ctx, itemID)
	now := j.config.Clock.Now()
	next, spent := now.Add(firstBackoff).Unix(), 1
	switch {
	case err != nil:
		j.config.Logger.Warn("plan: hunt: search failed", "item_id", itemID, "error", err)
		next = now.Add(inFlightRecheck).Unix()
	case outcome == OutcomeInFlight, outcome == OutcomeNoRoom, outcome == OutcomeNoAnswer:
		next, spent = now.Add(inFlightRecheck).Unix(), 0
	case outcome == OutcomeNotWanted:
		next, spent = Never, 0
	}
	if spent > 0 {
		j.mu.Lock()
		j.searched = append(j.searched, spentSearch{at: now, share: shareName})
		j.mu.Unlock()
	}
	if err := j.config.Hunt.Postpone(ctx, itemID, next); err != nil {
		j.config.Logger.Warn("plan: hunt: postpone failed", "item_id", itemID, "error", err)
	}
	return spent
}

// spentSince forgets the searches before cutoff and counts the rest.
func (j *HuntJob) spentSince(cutoff time.Time) int {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.forgetBefore(cutoff)
	return len(j.searched)
}

// forgetBefore drops the searches before cutoff; the caller holds mu.
func (j *HuntJob) forgetBefore(cutoff time.Time) {
	kept := j.searched[:0]
	for _, search := range j.searched {
		if search.at.After(cutoff) {
			kept = append(kept, search)
		}
	}
	j.searched = kept
}
