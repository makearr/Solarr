package media

import (
	"context"
	"time"

	"github.com/makearr/Solarr/internal/acquiring/cutoff"
	"github.com/makearr/Solarr/internal/acquiring/dispatch"
	"github.com/makearr/Solarr/internal/acquiring/indexer"
	"github.com/makearr/Solarr/internal/acquiring/judge"
	"github.com/makearr/Solarr/internal/acquiring/plan"
	"github.com/makearr/Solarr/internal/acquiring/rss"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/moving/renamejob"
	"github.com/makearr/Solarr/internal/scanning/scan"
)

// observer counts one module's capability calls towards its health.
type observer struct {
	registry *Registry
	key      Key
}

func (o observer) run(capability string, call func() error) error {
	return o.registry.Observe(o.key, capability, call)
}

// quiet observes a call that answers no error, so only a panic counts.
func (o observer) quiet(capability string, call func()) {
	_ = o.run(capability, func() error { call(); return nil })
}

// observed hands out a capability whose calls count for the module's health, so no caller can go around it.
func observed[T any](o observer, capability T) T {
	switch slot := any(&capability).(type) {
	case *Adding:
		*slot = observedAdding{*slot, o}
	case *Describing:
		*slot = observedDescribing{*slot, o}
	case *Refreshing:
		*slot = observedRefreshing{*slot, o}
	case *Merging:
		*slot = observedMerging{*slot, o}
	case *Detailing:
		*slot = observedDetailing{*slot, o}
	case *Renumbering:
		*slot = observedRenumbering{*slot, o}
	case *Franchising:
		*slot = observedFranchising{*slot, o}
	case *Picturing:
		*slot = observedPicturing{*slot, o}
	case *Rematching:
		*slot = observedRematching{*slot, o}
	case *PlacingFiles:
		*slot = observedPlacing{*slot, o}
	case *Enriching:
		*slot = observedEnriching{*slot, o}
	case *FilePreviewing:
		*slot = observedPreviewing{*slot, o}
	case *Scanning:
		*slot = observedScanning{*slot, o}
	case *Hunting:
		*slot = observedHunting{*slot, o}
	case *Renaming:
		*slot = observedRenaming{*slot, o}
	case *Feeding:
		*slot = observedFeeding{*slot, o}
	case *Narrating:
		*slot = observedNarrating{*slot, o}
	case *Upgrading:
		*slot = observedUpgrading{*slot, o}
	case *cutoff.Previewing:
		*slot = observedCutoffPreviewing{*slot, o}
	case *WeeklyReleasing:
		*slot = observedWeeklyReleasing{*slot, o}
	case *Following:
		*slot = observedFollowing{*slot, o}
	case *FollowSearching:
		*slot = observedFollowSearching{*slot, o}
	case *Monitoring:
		*slot = observedMonitoring{*slot, o}
	case *Searching:
		*slot = observedSearching{*slot, o}
	case *Profiling:
		*slot = observedProfiling{*slot, o}
	case *OrganisationProfiling:
		*slot = observedOrganisationProfiling{*slot, o}
	case *EmbeddedPicturing:
		*slot = observedEmbedded{*slot, o}
	case *ListResolving:
		*slot = observedLists{*slot, o}
	case *Recommending:
		*slot = observedRecommending{*slot, o}
	}
	return capability
}

type observedAdding struct {
	Adding
	o observer
}

func (w observedAdding) LookupWorks(ctx context.Context, lookup AddLookup) (found []AddCandidate, err error) {
	err = w.o.run("lookup", func() (e error) { found, e = w.Adding.LookupWorks(ctx, lookup); return })
	return found, err
}

func (w observedAdding) AddWork(ctx context.Context, request AddRequest) (result AddResult, err error) {
	err = w.o.run("add", func() (e error) { result, e = w.Adding.AddWork(ctx, request); return })
	return result, err
}

type observedDescribing struct {
	Describing
	o observer
}

func (w observedDescribing) DescribeWork(ctx context.Context, request DescribeRequest) (preview WorkPreview, err error) {
	err = w.o.run("describe", func() (e error) { preview, e = w.Describing.DescribeWork(ctx, request); return })
	return preview, err
}

type observedRefreshing struct {
	Refreshing
	o observer
}

func (w observedRefreshing) RefreshWork(ctx context.Context, workID int64) (duplicate bool, err error) {
	err = w.o.run("refresh", func() (e error) { duplicate, e = w.Refreshing.RefreshWork(ctx, workID); return })
	return duplicate, err
}

type observedMerging struct {
	Merging
	o observer
}

func (w observedMerging) AfterMerge(ctx context.Context, keepID int64) error {
	return w.o.run("merge", func() error { return w.Merging.AfterMerge(ctx, keepID) })
}

type observedDetailing struct {
	Detailing
	o observer
}

func (w observedDetailing) ReadDetails(ctx context.Context, workID int64) error {
	return w.o.run("details", func() error { return w.Detailing.ReadDetails(ctx, workID) })
}

type observedRenumbering struct {
	Renumbering
	o observer
}

func (w observedRenumbering) NumberingChoices(ctx context.Context, workID int64) (choices []Choice, current string, err error) {
	err = w.o.run("numbering", func() (e error) { choices, current, e = w.Renumbering.NumberingChoices(ctx, workID); return })
	return choices, current, err
}

func (w observedRenumbering) PlanNumbering(ctx context.Context, workID int64, basis string) (planned NumberingPlan, err error) {
	err = w.o.run("numbering", func() (e error) { planned, e = w.Renumbering.PlanNumbering(ctx, workID, basis); return })
	return planned, err
}

func (w observedRenumbering) ApplyNumbering(ctx context.Context, workID int64, basis string) (planned NumberingPlan, err error) {
	err = w.o.run("numbering", func() (e error) { planned, e = w.Renumbering.ApplyNumbering(ctx, workID, basis); return })
	return planned, err
}

func (w observedRenumbering) NamingAfter(ctx context.Context, workID int64, basis string) (naming Renaming, err error) {
	err = w.o.run("numbering", func() (e error) { naming, e = w.Renumbering.NamingAfter(ctx, workID, basis); return })
	return naming, err
}

type observedFranchising struct {
	Franchising
	o observer
}

func (w observedFranchising) MissingFranchiseMembers(ctx context.Context, categoryID, franchiseID int64) (members []FranchiseMember, err error) {
	err = w.o.run("franchise", func() (e error) {
		members, e = w.Franchising.MissingFranchiseMembers(ctx, categoryID, franchiseID)
		return
	})
	return members, err
}

func (w observedFranchising) FranchiseFacts(ctx context.Context, franchises []FranchiseRef) (facts map[int64]FranchiseFact) {
	w.o.quiet("franchise facts", func() { facts = w.Franchising.FranchiseFacts(ctx, franchises) })
	return facts
}

func (w observedFranchising) MonitorFranchise(ctx context.Context, categoryID, franchiseID int64, monitored bool) (added int, err error) {
	err = w.o.run("franchise", func() (e error) {
		added, e = w.Franchising.MonitorFranchise(ctx, categoryID, franchiseID, monitored)
		return
	})
	return added, err
}

type observedPicturing struct {
	Picturing
	o observer
}

func (w observedPicturing) WorkPictures(ctx context.Context, workID int64) (options []ImageOption, err error) {
	err = w.o.run("pictures", func() (e error) { options, e = w.Picturing.WorkPictures(ctx, workID); return })
	return options, err
}

func (w observedPicturing) PickWorkPicture(ctx context.Context, workID int64, imageURL string) error {
	return w.o.run("pictures", func() error { return w.Picturing.PickWorkPicture(ctx, workID, imageURL) })
}

type observedPlacing struct {
	PlacingFiles
	o observer
}

func (w observedPlacing) PlaceFile(ctx context.Context, categoryID, mediaObjectID int64, placement Placement, wholeFolder bool) (workID, placed int64, err error) {
	err = w.o.run("place", func() (e error) {
		workID, placed, e = w.PlacingFiles.PlaceFile(ctx, categoryID, mediaObjectID, placement, wholeFolder)
		return
	})
	return workID, placed, err
}

type observedRematching struct {
	Rematching
	o observer
}

func (w observedRematching) Rematch(ctx context.Context, categoryID, workID int64, placement Placement) (target int64, err error) {
	err = w.o.run("rematch", func() (e error) { target, e = w.Rematching.Rematch(ctx, categoryID, workID, placement); return })
	return target, err
}

type observedEnriching struct {
	Enriching
	o observer
}

func (w observedEnriching) StartPass(ctx context.Context, pass Pass, manual bool) (started, duplicate bool, err error) {
	err = w.o.run("enrich", func() (e error) { started, duplicate, e = w.Enriching.StartPass(ctx, pass, manual); return })
	return started, duplicate, err
}

type observedPreviewing struct {
	FilePreviewing
	o observer
}

func (w observedPreviewing) PreviewFileSetting(ctx context.Context, categoryID int64, key FileSettingKey, option string) (changed int, err error) {
	err = w.o.run("file preview", func() (e error) {
		changed, e = w.FilePreviewing.PreviewFileSetting(ctx, categoryID, key, option)
		return
	})
	return changed, err
}

type observedScanning struct {
	Scanning
	o observer
}

func (w observedScanning) ScanSweep() scan.Sweep {
	var sweep scan.Sweep
	w.o.quiet("scan setup", func() { sweep = w.Scanning.ScanSweep() })
	if sweep.Consumer != nil {
		sweep.Consumer = observedConsumer{sweep.Consumer, w.o}
	}
	return sweep
}

type observedConsumer struct {
	scan.Consumer
	o observer
}

func (w observedConsumer) Observe(ctx context.Context, root settings.RootFolder, categoryID int64, files []scan.Observed) error {
	return w.o.run("scan", func() error { return w.Consumer.Observe(ctx, root, categoryID, files) })
}

type observedHunting struct {
	Hunting
	o observer
}

func (w observedHunting) HuntSearch(ctx context.Context, itemID int64) (outcome plan.Outcome, err error) {
	err = w.o.run("hunt", func() (e error) { outcome, e = w.Hunting.HuntSearch(ctx, itemID); return })
	return outcome, err
}

type observedRenaming struct {
	Renaming
	o observer
}

func (w observedRenaming) NameFiles(ctx context.Context, category settings.Category, workID int64, files []renamejob.File) (named []renamejob.Named, err error) {
	err = w.o.run("rename", func() (e error) { named, e = w.Renaming.NameFiles(ctx, category, workID, files); return })
	return named, err
}

type observedFeeding struct {
	Feeding
	o observer
}

func (w observedFeeding) FeedIndexers(ctx context.Context) (indexers []judge.Conn, err error) {
	err = w.o.run("feed", func() (e error) { indexers, e = w.Feeding.FeedIndexers(ctx); return })
	return indexers, err
}

func (w observedFeeding) OfferFeed(ctx context.Context, conn judge.Conn, raws []indexer.RawItem, at time.Time) (tally rss.Tally) {
	w.o.quiet("feed offer", func() { tally = w.Feeding.OfferFeed(ctx, conn, raws, at) })
	return tally
}

type observedNarrating struct {
	Narrating
	o observer
}

func (w observedNarrating) Narration(ctx context.Context, categoryID, workID int64) (narration Narration, err error) {
	err = w.o.run("narration", func() (e error) { narration, e = w.Narrating.Narration(ctx, categoryID, workID); return })
	return narration, err
}

type observedUpgrading struct {
	Upgrading
	o observer
}

func (w observedUpgrading) CutoffPage(ctx context.Context, workID, afterID, limit int64) (items []library.CutoffItem, err error) {
	err = w.o.run("cutoff", func() (e error) { items, e = w.Upgrading.CutoffPage(ctx, workID, afterID, limit); return })
	return items, err
}

func (w observedUpgrading) CheckCutoff(ctx context.Context, snapshot *settings.Snapshot, item library.CutoffItem) (outcome cutoff.Outcome, err error) {
	err = w.o.run("cutoff", func() (e error) { outcome, e = w.Upgrading.CheckCutoff(ctx, snapshot, item); return })
	return outcome, err
}

type observedCutoffPreviewing struct {
	cutoff.Previewing
	o observer
}

func (w observedCutoffPreviewing) CutoffPage(ctx context.Context, workID, afterID, limit int64) (items []library.CutoffItem, err error) {
	err = w.o.run("cutoff", func() (e error) { items, e = w.Previewing.CutoffPage(ctx, workID, afterID, limit); return })
	return items, err
}

func (w observedCutoffPreviewing) CheckCutoff(ctx context.Context, snapshot *settings.Snapshot, item library.CutoffItem) (outcome cutoff.Outcome, err error) {
	err = w.o.run("cutoff", func() (e error) { outcome, e = w.Previewing.CheckCutoff(ctx, snapshot, item); return })
	return outcome, err
}

func (w observedCutoffPreviewing) StateUnder(ctx context.Context, snapshot *settings.Snapshot, category settings.Category, item library.CutoffItem) (state string, decided bool, err error) {
	err = w.o.run("cutoff preview", func() (e error) {
		state, decided, e = w.Previewing.StateUnder(ctx, snapshot, category, item)
		return
	})
	return state, decided, err
}

type observedFollowing struct {
	Following
	o observer
}

func (w observedFollowing) FollowCandidates(ctx context.Context, follow Follow) (candidates []FollowCandidate, err error) {
	err = w.o.run("follow", func() (e error) { candidates, e = w.Following.FollowCandidates(ctx, follow); return })
	return candidates, err
}

func (w observedFollowing) AddFollowed(ctx context.Context, follow Follow, candidate FollowCandidate) error {
	return w.o.run("follow add", func() error { return w.Following.AddFollowed(ctx, follow, candidate) })
}

type observedFollowSearching struct {
	FollowSearching
	o observer
}

func (w observedFollowSearching) SearchFollowed(ctx context.Context, follow Follow) error {
	return w.o.run("follow search", func() error { return w.FollowSearching.SearchFollowed(ctx, follow) })
}

type observedMonitoring struct {
	Monitoring
	o observer
}

func (w observedMonitoring) ApplyMonitorOption(ctx context.Context, categoryID, workID int64, option string, withSpecials bool) error {
	return w.o.run("monitor", func() error {
		return w.Monitoring.ApplyMonitorOption(ctx, categoryID, workID, option, withSpecials)
	})
}

type observedSearching struct {
	Searching
	o observer
}

func (w observedSearching) SearchWanted(ctx context.Context, search WantedSearch) (result judge.Result, err error) {
	err = w.o.run("search", func() (e error) { result, e = w.Searching.SearchWanted(ctx, search); return })
	return result, err
}

func (w observedSearching) GrabWanted(ctx context.Context, search WantedSearch) (result judge.Result, best dispatch.Best, err error) {
	err = w.o.run("grab", func() (e error) { result, best, e = w.Searching.GrabWanted(ctx, search); return })
	return result, best, err
}

type observedProfiling struct {
	Profiling
	o observer
}

func (w observedProfiling) KnownFor(ctx context.Context, personID, categoryID int64) (known []KnownFor, err error) {
	err = w.o.run("known for", func() (e error) { known, e = w.Profiling.KnownFor(ctx, personID, categoryID); return })
	return known, err
}

type observedOrganisationProfiling struct {
	OrganisationProfiling
	o observer
}

func (w observedOrganisationProfiling) OrganisationKnownFor(ctx context.Context, organisationID, categoryID int64) (known []KnownFor, err error) {
	err = w.o.run("organisation titles", func() (e error) {
		known, e = w.OrganisationProfiling.OrganisationKnownFor(ctx, organisationID, categoryID)
		return
	})
	return known, err
}

type observedEmbedded struct {
	EmbeddedPicturing
	o observer
}

func (w observedEmbedded) EmbeddedPicture(ctx context.Context, workID int64) (picture []byte, err error) {
	err = w.o.run("embedded picture", func() (e error) { picture, e = w.EmbeddedPicturing.EmbeddedPicture(ctx, workID); return })
	return picture, err
}

func (w observedEmbedded) RemakeEmbeddedPicture(ctx context.Context, workID int64) error {
	return w.o.run("embedded picture", func() error { return w.EmbeddedPicturing.RemakeEmbeddedPicture(ctx, workID) })
}

type observedLists struct {
	ListResolving
	o observer
}

func (w observedLists) ResolveListEntry(ctx context.Context, entry ListEntry) (match ListMatch, err error) {
	err = w.o.run("import list", func() (e error) { match, e = w.ListResolving.ResolveListEntry(ctx, entry); return })
	return match, err
}

type observedRecommending struct {
	Recommending
	o observer
}

func (w observedRecommending) RecommendationFeeds(ctx context.Context, categoryID int64) (usable []RecommendationFeed, unavailable map[RecommendationFeed]string) {
	w.o.quiet("discover sources", func() { usable, unavailable = w.Recommending.RecommendationFeeds(ctx, categoryID) })
	return usable, unavailable
}

func (w observedRecommending) Recommend(ctx context.Context, query RecommendQuery) (items []Recommendation, more bool, err error) {
	err = w.o.run("discover", func() (e error) { items, more, e = w.Recommending.Recommend(ctx, query); return })
	return items, more, err
}

// RowOptions keeps the choices of an own row reachable through the wrapper, counted like the reads.
func (w observedRecommending) RowOptions(ctx context.Context, categoryID int64, field RowField, query, region string) (options []RowOption, err error) {
	err = w.o.run("discover", func() (e error) {
		options, e = RowOptionsOf(ctx, w.Recommending, categoryID, field, query, region)
		return
	})
	return options, err
}

type observedWeeklyReleasing struct {
	WeeklyReleasing
	o observer
}

func (w observedWeeklyReleasing) ReleasesOfWeek(ctx context.Context, categoryID int64, year, week int) (listed ReleaseWeek, err error) {
	err = w.o.run("release week", func() (e error) { listed, e = w.WeeklyReleasing.ReleasesOfWeek(ctx, categoryID, year, week); return })
	return listed, err
}
