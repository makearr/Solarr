package app

import (
	"context"
	"time"

	"github.com/makearr/Solarr/internal/acquiring/plan"
	"github.com/makearr/Solarr/internal/acquiring/rss"
	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/priority"
	"github.com/makearr/Solarr/internal/identify/score"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

// registerPlanJobs wires M1c's planner, hunt and RSS sync: what is missing is found without being asked.
func (p *process) registerPlanJobs(registry *jobs.Registry, executor *jobs.Executor) error {
	if err := registry.Register(plan.Definition); err != nil {
		return err
	}
	if err := registry.Register(plan.HuntDefinition); err != nil {
		return err
	}
	hunt := library.NewHunt(p.library)
	wall := clock.NewSystem()
	executor.Handle(plan.JobType, plan.NewJob(plan.JobConfig{
		Hunt: hunt, Facts: p.planFacts, Clock: clock.NewSystem(), Logger: p.logger,
		Searchable: func(item library.PlanInput) bool { return plan.SearchedOnItsOwn(item.SatisfactionKind) },
	}))
	p.hunt = plan.NewHuntJob(plan.HuntConfig{
		Hunt: hunt, PerHour: p.searchesPerHour, Search: p.huntSearch,
		Lane: func(ctx context.Context, share string) context.Context {
			if share == plan.ShareNewRelease {
				return httpx.WithPriority(ctx, httpx.PriorityFresh)
			}
			return ctx
		},
		Mode: func(context.Context) (library.HuntMode, error) {
			return library.HuntMode(p.cache.Snapshot().PrioritySettings().HuntMode), nil
		},
		Gaps: func(categoryID int64) bool {
			snapshot := p.cache.Snapshot()
			if category, found := snapshot.Category(categoryID); found && category.HuntOldMissing != nil {
				return *category.HuntOldMissing
			}
			return snapshot.HuntGaps()
		},
		NewReleaseDays: func() int { return int(p.cache.Snapshot().PrioritySettings().NewReleaseDays) }, Clock: clock.NewSystem(), Logger: p.logger,
		Interval: func() time.Duration {
			return jobs.CadenceInterval(p.cache.Snapshot().ScheduleCadences(huntTaskKey, huntScheduleCron), huntScheduleCron, wall.Now())
		},
		Libraries: func(context.Context) ([]plan.LibraryShare, error) {
			snapshot := p.cache.Snapshot()
			general := snapshot.SearchSplit()
			categories := snapshot.Categories()
			shares := make([]plan.LibraryShare, len(categories))
			for index, category := range categories {
				shares[index] = plan.LibraryShare{CategoryID: category.ID}
				if !p.kindUnsearched(category) && category.HuntEnabled {
					shares[index] = libraryShare(category.ID, category.SearchShare, category.EffectiveSplit(general))
				}
			}
			return shares, nil
		},
	})
	// The hunt's budget is zero in safe mode, so the run does nothing; say so once per run.
	executor.Handle(plan.HuntJobType, jobs.HandlerFunc(func(ctx context.Context, job jobs.Job) error {
		if p.config.SafeMode {
			p.logger.Info("skipped: safe mode", "job", string(job.Type))
		}
		return p.hunt.Run(ctx, job)
	}))
	if err := registry.Register(rss.Definition); err != nil {
		return err
	}
	feed := rss.NewJob(rss.Config{Sources: p.feedSources, Clock: clock.NewSystem(), Logger: p.logger})
	// What an indexer just published is new content: its requests queue ahead of background fill.
	executor.Handle(rss.JobType, p.unlessSafe(jobs.HandlerFunc(func(ctx context.Context, job jobs.Job) error {
		return feed.Run(httpx.WithPriority(ctx, httpx.PriorityFresh), job)
	})))
	return nil
}

// feedSources lists the media types that take part in the RSS sync, in registration order.
func (p *process) feedSources() []rss.Source {
	var sources []rss.Source
	for _, descriptor := range p.media.Descriptors() {
		if feed, ok := media.Capability[media.Feeding](p.media, descriptor.Key); ok {
			sources = append(sources, rss.Source{Name: string(descriptor.Key), Feed: feed})
		}
	}
	return sources
}

func (p *process) enqueueRSS(ctx context.Context) (jobs.EnqueueResult, error) {
	return p.queue.Enqueue(ctx, jobs.Request{
		Type: rss.JobType, ActionKey: string(rss.JobType), Priority: jobs.PriorityNormal, Payload: []byte("{}"),
	})
}

// planFacts reads the priority policy and every library's rank fresh for one planner pass.
func (p *process) planFacts(context.Context) (plan.Facts, error) {
	snapshot := p.cache.Snapshot()
	stored := snapshot.PrioritySettings()
	weights := priority.DefaultWeights()
	weights.UserRequest, weights.NewRelease = stored.UserRequestWeight, stored.NewReleaseWeight
	weights.Gap, weights.Upgrade = stored.GapWeight, stored.UpgradeWeight
	ranks := make(map[int64]int64)
	for _, category := range snapshot.Categories() {
		ranks[category.ID] = category.PriorityRank
	}
	return plan.Facts{
		Policy:  plan.Policy{Weights: weights, NewReleaseDays: int(stored.NewReleaseDays), RSSFreshHours: int(*stored.RSSFreshHours)},
		Upgrade: p.upgradeRules(snapshot), UpgradeWindows: upgradeWindows(snapshot),
		Admits: p.ratingAdmits,
		CategoryRank: func(categoryID int64) int64 {
			if rank, found := ranks[categoryID]; found {
				return rank
			}
			return 100
		},
	}, nil
}

// upgradeRules reads each library's upgrade hysteresis from its first quality profile (section 9.2), the
// shipped 24 hours and three imports where it states none.
func (p *process) upgradeRules(snapshot *settings.Snapshot) func(categoryID int64) plan.UpgradeRules {
	rules := make(map[int64]plan.UpgradeRules)
	for _, category := range snapshot.Categories() {
		found := plan.UpgradeRules{MinFileAge: 24 * time.Hour, MaxPerWindow: 3}
		if len(category.QualityProfileIDs) > 0 {
			if profile, ok := snapshot.QualityProfile(category.QualityProfileIDs[0]); ok {
				if policy, err := score.ParseUpgrade([]byte(profile.UpgradeJSON)); err == nil {
					if policy.MinFileAge > 0 {
						found.MinFileAge = time.Duration(policy.MinFileAge)
					}
					if policy.MaxPerWindow > 0 {
						found.MaxPerWindow = int64(policy.MaxPerWindow)
					}
				}
			}
		}
		rules[category.ID] = found
	}
	return func(categoryID int64) plan.UpgradeRules {
		if found, ok := rules[categoryID]; ok {
			return found
		}
		return plan.UpgradeRules{MinFileAge: 24 * time.Hour, MaxPerWindow: 3}
	}
}

// upgradeWindows reads the window of each library whose first quality profile states one.
func upgradeWindows(snapshot *settings.Snapshot) map[int64]time.Duration {
	windows := make(map[int64]time.Duration)
	for _, category := range snapshot.Categories() {
		if len(category.QualityProfileIDs) == 0 {
			continue
		}
		profile, ok := snapshot.QualityProfile(category.QualityProfileIDs[0])
		if !ok {
			continue
		}
		if policy, err := score.ParseUpgrade([]byte(profile.UpgradeJSON)); err == nil && policy.Window > 0 {
			windows[category.ID] = time.Duration(policy.Window)
		}
	}
	return windows
}

// searchesPerHour is the hunt's budget; with no indexer enabled there is nothing to spend it on. It counts settings rows,
// not connections: a media type no indexer serves costs no budget in its own hunt.
func (p *process) searchesPerHour(ctx context.Context) (int, error) {
	if p.config.SafeMode || p.solarrMode().SearchesStopped() {
		return 0, nil
	}
	enabled, err := p.enabledIndexers(ctx)
	if err != nil || enabled == 0 {
		return 0, err
	}
	return int(*p.cache.Snapshot().PrioritySettings().SearchesPerHour), nil
}

// enabledIndexers counts the enabled indexers from settings; building their connections asks every one for its capabilities.
func (p *process) enabledIndexers(ctx context.Context) (int, error) {
	configured, err := p.cache.Indexers(ctx)
	if err != nil {
		return 0, err
	}
	enabled := 0
	for _, indexer := range configured {
		if indexer.Enabled {
			enabled++
		}
	}
	return enabled, nil
}

// huntSearch hands one item the hunt chose to its library's media type, if it is still wanted and there is room.
func (p *process) huntSearch(ctx context.Context, itemID int64) (plan.Outcome, error) {
	item, err := library.NewDesired(p.library).Get(ctx, itemID)
	if err != nil {
		return plan.OutcomeNotWanted, err
	}
	if item.Monitored != 1 || (item.State != "MISSING" && item.State != "PARTIAL" && item.State != "UPGRADABLE") {
		return plan.OutcomeNotWanted, nil
	}
	if room, measured := p.cache.Snapshot().AcquisitionHeadroom(item.CategoryID); measured && room <= 0 {
		return plan.OutcomeNoRoom, nil
	}
	category, found := p.cache.Snapshot().Category(item.CategoryID)
	if !found {
		return plan.OutcomeNotWanted, nil
	}
	hunting, ok := media.Capability[media.Hunting](p.media, media.Key(category.MediaType))
	if !ok {
		return plan.OutcomeNotWanted, nil
	}
	return hunting.HuntSearch(ctx, itemID)
}

// searchStatus is an album page's F2 line: when it was and will be searched, and if not, why.
func (p *process) searchStatus(ctx context.Context, itemID int64) (apiserver.WantedRow, error) {
	item, err := library.NewDesired(p.library).Get(ctx, itemID)
	if err != nil {
		return apiserver.WantedRow{}, err
	}
	hunt := library.NewHunt(p.library)
	entry, planned, err := hunt.Entry(ctx, itemID)
	if err != nil {
		return apiserver.WantedRow{}, err
	}
	held, err := hunt.Held(ctx, itemID)
	if err != nil {
		return apiserver.WantedRow{}, err
	}
	_, inFlight, err := library.NewAcquisitions(p.library).InFlightForItem(ctx, itemID)
	if err != nil {
		return apiserver.WantedRow{}, err
	}
	enabled, err := p.enabledIndexers(ctx)
	if err != nil {
		return apiserver.WantedRow{}, err
	}
	snapshot := p.cache.Snapshot()
	room, measured := snapshot.AcquisitionHeadroom(item.CategoryID)
	now := clock.NewSystem().Now()
	peerID, peerReason, _, waiting, err := library.NewPeers(p.library).Waiting(ctx, itemID)
	if err != nil {
		return apiserver.WantedRow{}, err
	}
	var peerWhy plan.Why
	var peerName string
	// A wait for a pairing that is gone says nothing.
	if peer, found := snapshot.Peer(peerID); waiting && found {
		peerWhy, peerName = plan.Why(peerReason), peer.Name
	}
	why := plan.Explain(plan.Circumstances{
		Monitored: item.Monitored == 1, State: item.State, Searchable: plan.SearchedOnItsOwn(item.SatisfactionKind),
		InFlight: inFlight, Held: held, Peer: peerWhy, Indexers: enabled, PerHour: int(*snapshot.PrioritySettings().SearchesPerHour),
		NoRoom: measured && room <= 0, Planned: planned && entry.EligibleAfter != plan.Never, ReleaseDate: entry.ReleaseDate,
	}, now)
	status := apiserver.WantedRow{LastSearchedAt: entry.LastSearchedAt, SearchCount: entry.SearchCount, AutomaticSearch: string(why)}
	if why == peerWhy {
		status.PeerName = peerName
	}
	if why == plan.WhyScheduled || why == plan.WhyWaitingForRelease {
		// A search the planner has not replanned since still counts toward the backoff.
		status.NextSearchAt = max(entry.EligibleAfter, plan.RetryAfter(entry.LastSearchedAt, entry.SearchCount, entry.AfterFailure), now.Unix())
	}
	return status, nil
}

func (p *process) enqueuePlan(ctx context.Context) (jobs.EnqueueResult, error) {
	return p.queue.Enqueue(ctx, jobs.Request{
		Type: plan.JobType, ActionKey: string(plan.JobType), Priority: jobs.PriorityLow, Payload: []byte("{}"),
	})
}

func (p *process) enqueueHunt(ctx context.Context) (jobs.EnqueueResult, error) {
	return p.queue.Enqueue(ctx, jobs.Request{
		Type: plan.HuntJobType, ActionKey: string(plan.HuntJobType), Priority: jobs.PriorityLow, Payload: []byte("{}"),
	})
}

// huntBudget answers the hunt's spending for the API; before the hunt is built it is not running.
func (p *process) huntBudget(ctx context.Context) (apiserver.HuntBudgetView, error) {
	if p.hunt == nil {
		return apiserver.HuntBudgetView{}, nil
	}
	use, err := p.hunt.Budget(ctx)
	if err != nil {
		return apiserver.HuntBudgetView{}, err
	}
	return apiserver.HuntBudgetView{PerHour: use.PerHour, NewRelease: use.Spent[plan.ShareNewRelease], Gap: use.Spent[plan.ShareGap], Upgrade: use.Spent[plan.ShareUpgrade]}, nil
}

// kindUnsearched says the library's kind (podcasts, news) is never searched for: the hunt leaves it out.
func (p *process) kindUnsearched(category settings.Category) bool {
	for _, descriptor := range p.media.Descriptors() {
		if string(descriptor.Key) != category.MediaType {
			continue
		}
		for _, kind := range descriptor.Kinds {
			if kind.Key == category.Kind {
				return kind.Unsearched
			}
		}
	}
	return false
}

// shareScale keeps a library's weights whole numbers when its share is spread over a split.
const shareScale = 1000

// libraryShare spreads a library's share of the whole budget over its split: the three weights add up to the share
// (times shareScale), so a library's part of the budget follows its share and the kinds within it follow the split.
func libraryShare(categoryID, share int64, split settings.SearchSplit) plan.LibraryShare {
	total := split.New + split.Gap + split.Upgrade
	if share <= 0 || total <= 0 {
		return plan.LibraryShare{CategoryID: categoryID}
	}
	of := func(weight int64) int64 { return share * weight * shareScale / total }
	return plan.LibraryShare{CategoryID: categoryID, New: of(split.New), Gap: of(split.Gap), Upgrade: of(split.Upgrade)}
}
