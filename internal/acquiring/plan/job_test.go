package plan_test

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/acquiring/plan"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/storetest"
	"github.com/makearr/Solarr/internal/identify/priority"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/migrations"
)

type env struct {
	store    *store.Store
	clock    *clock.Fake
	perHour  int
	outcome  plan.Outcome
	searched []int64
	// gapsOff turns the search of old missing items off; gapsOffIn does it for one library only.
	gapsOff   bool
	gapsOffIn map[int64]bool
	// shares, when set, are the libraries the hunt serves.
	shares []plan.LibraryShare
}

func newEnv(t *testing.T) *env {
	t.Helper()
	directory := t.TempDir()
	backups := filepath.Join(directory, "backups")
	if err := os.MkdirAll(backups, 0o755); err != nil {
		t.Fatal(err)
	}
	fake := clock.NewFakeAtEpoch()
	fake.Set(time.Date(2026, time.September, 29, 12, 0, 0, 0, time.UTC))
	opened, err := storetest.Open(t, fake, store.Config{
		Name: "library", Path: filepath.Join(directory, "library.db"), Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = opened.Close() })
	owner, err := migrations.Library()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(t.Context(), opened, backups, owner); err != nil {
		t.Fatal(err)
	}
	return &env{store: opened, clock: fake, perHour: 10}
}

// album adds a wanted album; monitored false makes it one nobody asked to search.
func (e *env) album(t *testing.T, title string, monitored bool) int64 {
	t.Helper()
	return e.albumIn(t, title, monitored, 1)
}

// albumIn is album in one library.
func (e *env) albumIn(t *testing.T, title string, monitored bool, categoryID int64) int64 {
	t.Helper()
	workIDs, err := library.NewIdentity(e.store).ResolveWorks(t.Context(), e.clock.Now(), []library.WorkLink{{
		Provider: "musicbrainz:release-group", ExternalID: "rg-" + title, Confidence: 1,
		Work: library.WorkIdentity{MediaType: "music", CanonicalTitle: title},
	}})
	if err != nil {
		t.Fatal(err)
	}
	item, err := library.NewDesired(e.store).EnsureAlbumItem(t.Context(), library.AlbumRequest{
		WorkID: workIDs[0], CategoryID: categoryID, ProfileID: 1, Monitored: monitored,
	})
	if err != nil {
		t.Fatal(err)
	}
	return item.ID
}

func (e *env) planPass(t *testing.T) {
	t.Helper()
	job := plan.NewJob(plan.JobConfig{
		Hunt: library.NewHunt(e.store), Clock: e.clock, Logger: slog.New(slog.DiscardHandler),
		Facts: func(context.Context) (plan.Facts, error) {
			return plan.Facts{
				Policy:       plan.Policy{Weights: priority.DefaultWeights(), NewReleaseDays: 7},
				CategoryRank: func(int64) int64 { return 1 },
			}, nil
		},
		Searchable: func(item library.PlanInput) bool { return item.SatisfactionKind == "SET" },
	})
	if err := job.Run(t.Context(), jobs.Job{Type: plan.JobType}); err != nil {
		t.Fatalf("plan Run: %v", err)
	}
}

func (e *env) huntJob() *plan.HuntJob {
	config := plan.HuntConfig{
		Hunt: library.NewHunt(e.store), Clock: e.clock, Logger: slog.New(slog.DiscardHandler),
		PerHour: func(context.Context) (int, error) { return e.perHour, nil },
		Gaps:    func(categoryID int64) bool { return !e.gapsOff && !e.gapsOffIn[categoryID] },
		Search: func(ctx context.Context, itemID int64) (plan.Outcome, error) {
			e.searched = append(e.searched, itemID)
			if e.outcome == plan.OutcomeSearched {
				return e.outcome, library.NewDesired(e.store).RecordSearched(ctx, itemID, e.clock.Now().Unix())
			}
			return e.outcome, nil
		},
	}
	if e.shares != nil {
		config.Libraries = func(context.Context) ([]plan.LibraryShare, error) { return e.shares, nil }
	}
	return plan.NewHuntJob(config)
}

func run(t *testing.T, hunt *plan.HuntJob) {
	t.Helper()
	if err := hunt.Run(t.Context(), jobs.Job{Type: plan.HuntJobType}); err != nil {
		t.Fatalf("hunt Run: %v", err)
	}
}

func TestHuntSearchesOnlyMonitoredMissingAlbums(t *testing.T) {
	e := newEnv(t)
	wanted := e.album(t, "Zanuvode", true)
	e.album(t, "Unwanted", false)
	e.planPass(t)

	run(t, e.huntJob())
	if !slices.Equal(e.searched, []int64{wanted}) {
		t.Fatalf("searched %v, want only %d", e.searched, wanted)
	}
}

// Nothing is searched until a plan pass has queued it: the hunt reads hunt_queue, never desired_item.
func TestHuntSearchesNothingBeforeThePlanner(t *testing.T) {
	e := newEnv(t)
	e.album(t, "Zanuvode", true)
	run(t, e.huntJob())
	if len(e.searched) != 0 {
		t.Fatalf("searched %v before any plan pass", e.searched)
	}
}

func TestHuntSpendsNoMoreThanTheHourlyBudget(t *testing.T) {
	e := newEnv(t)
	e.perHour = 2
	for _, title := range []string{"A", "B", "C"} {
		e.album(t, title, true)
	}
	e.planPass(t)
	hunt := e.huntJob()

	run(t, hunt)
	e.clock.Advance(30 * time.Minute)
	run(t, hunt)
	if len(e.searched) != 2 {
		t.Fatalf("searched %v within one hour, want 2", e.searched)
	}
	e.clock.Advance(31 * time.Minute)
	run(t, hunt)
	if len(e.searched) != 3 {
		t.Fatalf("searched %v once the hour passed, want all 3", e.searched)
	}
}

func TestHuntBudgetCountsTheLastHourBySpentShare(t *testing.T) {
	e := newEnv(t)
	e.perHour = 5
	e.album(t, "A", true)
	e.album(t, "B", true)
	e.planPass(t)
	hunt := e.huntJob()
	run(t, hunt)

	use, err := hunt.Budget(t.Context())
	if err != nil {
		t.Fatalf("Budget: %v", err)
	}
	if use.PerHour != 5 || use.Spent[plan.ShareNewRelease]+use.Spent[plan.ShareGap]+use.Spent[plan.ShareUpgrade] != 2 {
		t.Fatalf("budget = %+v, want 2 of 5 spent", use)
	}
	e.clock.Advance(61 * time.Minute)
	if use, _ = hunt.Budget(t.Context()); use.Spent[plan.ShareGap]+use.Spent[plan.ShareNewRelease] != 0 {
		t.Fatalf("budget after the window = %+v, want nothing spent", use)
	}
}

// A searched album waits out its backoff, and the planner keeps that backoff when it replans.
func TestHuntBacksOffASearchedAlbumAcrossPlanPasses(t *testing.T) {
	e := newEnv(t)
	item := e.album(t, "Zanuvode", true)
	e.planPass(t)
	hunt := e.huntJob()
	run(t, hunt)

	e.clock.Advance(2 * time.Hour)
	e.planPass(t)
	run(t, hunt)
	if len(e.searched) != 1 {
		t.Fatalf("searched %v two hours after a search, want one search", e.searched)
	}
	e.clock.Advance(4*time.Hour + time.Minute)
	e.planPass(t)
	run(t, hunt)
	if !slices.Equal(e.searched, []int64{item, item}) {
		t.Fatalf("searched %v after the six-hour backoff, want a second search", e.searched)
	}
}

func TestHuntDoesNotChargeTheBudgetForADownloadOnItsWay(t *testing.T) {
	e := newEnv(t)
	e.perHour = 1
	e.album(t, "A", true)
	e.album(t, "B", true)
	e.planPass(t)
	e.outcome = plan.OutcomeInFlight

	run(t, e.huntJob())
	if len(e.searched) != 2 {
		t.Fatalf("looked at %v, want both: an album with a download on its way costs nothing", e.searched)
	}
}

func TestHuntDropsAnAlbumNoLongerWanted(t *testing.T) {
	e := newEnv(t)
	e.album(t, "Zanuvode", true)
	e.planPass(t)
	e.outcome = plan.OutcomeNotWanted
	hunt := e.huntJob()
	run(t, hunt)

	e.clock.Advance(30 * 24 * time.Hour)
	run(t, hunt)
	if len(e.searched) != 1 {
		t.Fatalf("looked at %v, want the unwanted album dropped until the planner says otherwise", e.searched)
	}
}

func TestHuntDoesNotChargeTheBudgetWhileTheLibraryHasNoRoom(t *testing.T) {
	e := newEnv(t)
	e.perHour = 1
	e.album(t, "A", true)
	e.album(t, "B", true)
	e.planPass(t)
	e.outcome = plan.OutcomeNoRoom
	hunt := e.huntJob()

	run(t, hunt)
	if len(e.searched) != 2 {
		t.Fatalf("looked at %v, want both: a library with no room costs no budget", e.searched)
	}
	e.clock.Advance(30 * time.Minute)
	run(t, hunt)
	if len(e.searched) != 2 {
		t.Fatalf("looked at %v within the hour, want them left alone until it passes", e.searched)
	}
}

// upgradable makes a monitored album complete-but-below-cutoff, as the cutoff job does.
func (e *env) upgradable(t *testing.T, title string) int64 {
	t.Helper()
	id := e.album(t, title, true)
	desired := library.NewDesired(e.store)
	if err := desired.SetAlbumState(t.Context(), id, "UPGRADABLE", 1); err != nil {
		t.Fatal(err)
	}
	return id
}

// Section 9.4: upgrades are promised a fifth of the hour's searches, and what a class leaves unused goes to the other.
func TestHuntKeepsAFifthOfTheBudgetForUpgradesAndSpillsTheRest(t *testing.T) {
	e := newEnv(t)
	e.perHour = 5
	for _, title := range []string{"A", "B", "C", "D", "E", "F"} {
		e.album(t, title, true)
	}
	upgrade := e.upgradable(t, "Up")
	e.planPass(t)
	run(t, e.huntJob())
	if len(e.searched) != 5 || !slices.Contains(e.searched, upgrade) {
		t.Fatalf("searched %v, want 5 searches including the upgrade %d", e.searched, upgrade)
	}

	spill := newEnv(t)
	spill.perHour = 5
	for _, title := range []string{"A", "B", "C"} {
		spill.upgradable(t, title)
	}
	spill.planPass(t)
	run(t, spill.huntJob())
	if len(spill.searched) != 3 {
		t.Fatalf("with nothing missing, searched %v, want all 3 upgrades", spill.searched)
	}
}

// Each run spends its part of the hourly budget, so searches spread over the hour (user, 2026-10-23).
func TestHuntSpreadsTheHourlyBudgetOverItsRuns(t *testing.T) {
	e := newEnv(t)
	e.perHour = 8
	for _, title := range []string{"A", "B", "C", "D", "E", "F"} {
		e.album(t, title, true)
	}
	e.planPass(t)
	hunt := plan.NewHuntJob(plan.HuntConfig{
		Hunt: library.NewHunt(e.store), Clock: e.clock, Logger: slog.New(slog.DiscardHandler),
		PerHour:  func(context.Context) (int, error) { return e.perHour, nil },
		Interval: func() time.Duration { return 15 * time.Minute },
		Search: func(ctx context.Context, itemID int64) (plan.Outcome, error) {
			e.searched = append(e.searched, itemID)
			return plan.OutcomeSearched, library.NewDesired(e.store).RecordSearched(ctx, itemID, e.clock.Now().Unix())
		},
	})

	run(t, hunt)
	if len(e.searched) != 2 {
		t.Fatalf("first run of four an hour searched %d, want 2 of 8", len(e.searched))
	}
	e.clock.Advance(15 * time.Minute)
	run(t, hunt)
	if len(e.searched) != 4 {
		t.Fatalf("second run searched %d in all, want 4", len(e.searched))
	}
}

// The searches are dealt to the libraries by their shares; a library with share 0 is never searched, and what one
// cannot use goes to the others (user, 2026-10-23).
func TestHuntDealsSearchesToLibrariesByShare(t *testing.T) {
	e := newEnv(t)
	e.perHour = 8
	inLibrary := map[int64]int64{}
	for index := range 8 {
		inLibrary[e.albumIn(t, fmt.Sprintf("Music %d", index), true, 1)] = 1
		inLibrary[e.albumIn(t, fmt.Sprintf("Series %d", index), true, 2)] = 2
		inLibrary[e.albumIn(t, fmt.Sprintf("Movies %d", index), true, 3)] = 3
	}
	e.planPass(t)
	shares := []plan.LibraryShare{{CategoryID: 1, New: 3, Gap: 3, Upgrade: 3}, {CategoryID: 2, New: 1, Gap: 1, Upgrade: 1}, {CategoryID: 3}}
	hunt := plan.NewHuntJob(plan.HuntConfig{
		Hunt: library.NewHunt(e.store), Clock: e.clock, Logger: slog.New(slog.DiscardHandler),
		PerHour:   func(context.Context) (int, error) { return e.perHour, nil },
		Libraries: func(context.Context) ([]plan.LibraryShare, error) { return shares, nil },
		Search: func(ctx context.Context, itemID int64) (plan.Outcome, error) {
			e.searched = append(e.searched, itemID)
			return plan.OutcomeSearched, library.NewDesired(e.store).RecordSearched(ctx, itemID, e.clock.Now().Unix())
		},
	})

	run(t, hunt)
	count := func() map[int64]int {
		counts := map[int64]int{}
		for _, id := range e.searched {
			counts[inLibrary[id]]++
		}
		return counts
	}
	if got, want := count(), map[int64]int{1: 6, 2: 2}; !maps.Equal(got, want) {
		t.Fatalf("searches by library = %v, want %v", got, want)
	}

	// Two of the first library's albums are left; the third library still gets nothing.
	e.clock.Advance(61 * time.Minute)
	e.perHour = 6
	run(t, hunt)
	if got, want := count(), map[int64]int{1: 8, 2: 6}; !maps.Equal(got, want) {
		t.Fatalf("searches by library after the second hour = %v, want %v", got, want)
	}
}

// A library's weight is per kind of search: with no share in upgrades its upgrades wait while its gaps are still searched.
func TestHuntDealsEachKindOfSearchByTheLibrariesShareInIt(t *testing.T) {
	e := newEnv(t)
	e.perHour = 10
	noUpgrades := e.albumIn(t, "Gap", true, 1)
	upgradeIn := func(title string, categoryID int64) int64 {
		id := e.albumIn(t, title, true, categoryID)
		if err := library.NewDesired(e.store).SetAlbumState(t.Context(), id, "UPGRADABLE", 1); err != nil {
			t.Fatal(err)
		}
		return id
	}
	blocked := upgradeIn("Blocked upgrade", 1)
	allowed := upgradeIn("Allowed upgrade", 2)
	e.planPass(t)
	e.shares = []plan.LibraryShare{{CategoryID: 1, New: 1, Gap: 1}, {CategoryID: 2, New: 1, Gap: 1, Upgrade: 1}}

	run(t, e.huntJob())
	if !slices.Contains(e.searched, noUpgrades) || !slices.Contains(e.searched, allowed) || slices.Contains(e.searched, blocked) {
		t.Fatalf("searched %v, want the gap %d and the upgrade %d but not the upgrade %d of the library with no upgrade share", e.searched, noUpgrades, allowed, blocked)
	}
}

func TestHuntSkipsOldMissingItemsWhenGapsAreOff(t *testing.T) {
	e := newEnv(t)
	e.album(t, "Zanuvode", true)
	e.planPass(t)
	e.gapsOff = true

	run(t, e.huntJob())
	if len(e.searched) != 0 {
		t.Fatalf("searched %v with gaps off, want nothing", e.searched)
	}
	e.gapsOff = false
	run(t, e.huntJob())
	if len(e.searched) != 1 {
		t.Fatalf("searched %v with gaps on, want the album", e.searched)
	}
}

func TestHuntSkipsOldMissingItemsOnlyOfTheLibraryThatTurnedThemOff(t *testing.T) {
	e := newEnv(t)
	skipped := e.albumIn(t, "Zanuvode", true, 1)
	kept := e.albumIn(t, "Quilmora", true, 2)
	e.planPass(t)
	e.gapsOffIn = map[int64]bool{1: true}
	e.shares = []plan.LibraryShare{{CategoryID: 1, New: 1, Gap: 1, Upgrade: 1}, {CategoryID: 2, New: 1, Gap: 1, Upgrade: 1}}

	run(t, e.huntJob())
	if len(e.searched) != 1 || e.searched[0] != kept || e.searched[0] == skipped {
		t.Fatalf("searched %v, want only the album %d of the library that still searches old missing items", e.searched, kept)
	}
}

func TestHuntDoesNotChargeTheBudgetForASearchNoIndexerAnswered(t *testing.T) {
	e := newEnv(t)
	e.perHour = 1
	e.album(t, "A", true)
	e.album(t, "B", true)
	e.album(t, "C", true)
	e.planPass(t)
	e.outcome = plan.OutcomeNoAnswer
	hunt := e.huntJob()

	run(t, hunt)
	if len(e.searched) != 3 {
		t.Fatalf("looked at %v, want all three: nothing was asked of an indexer, so no budget is spent", e.searched)
	}
	e.clock.Advance(30 * time.Minute)
	run(t, hunt)
	if len(e.searched) != 3 {
		t.Fatalf("looked at %v within the hour, want them left alone until the recheck", e.searched)
	}
	e.clock.Advance(31 * time.Minute)
	run(t, hunt)
	if len(e.searched) != 6 {
		t.Fatalf("looked at %v after the recheck, want all three again", e.searched)
	}
}

// The budget page answers while a hunt is inside a slow search (HUNT-1); a second run starts nothing.
func TestBudgetAnswersWhileAHuntRuns(t *testing.T) {
	e := newEnv(t)
	e.album(t, "A", true)
	e.planPass(t)
	inSearch, release := make(chan struct{}), make(chan struct{})
	hunt := plan.NewHuntJob(plan.HuntConfig{
		Hunt: library.NewHunt(e.store), Clock: e.clock, Logger: slog.New(slog.DiscardHandler),
		PerHour: func(context.Context) (int, error) { return e.perHour, nil },
		Search: func(context.Context, int64) (plan.Outcome, error) {
			close(inSearch)
			<-release
			return plan.OutcomeSearched, nil
		},
	})
	done := make(chan struct{})
	go func() {
		defer close(done)
		run(t, hunt)
	}()
	<-inSearch
	answered := make(chan error, 1)
	go func() { _, err := hunt.Budget(t.Context()); answered <- err }()
	select {
	case err := <-answered:
		if err != nil {
			t.Fatalf("Budget: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Budget waited for the running hunt")
	}
	run(t, hunt) // a second run while one searches returns at once
	close(release)
	<-done
}

// Each library's own split shapes its part of the budget: the kinds' budgets are the libraries' weights added up, so a
// library that only upgrades is given the upgrade part of the budget, whatever the other library leaves unused.
func TestHuntBudgetsTheKindsByTheLibrariesOwnSplit(t *testing.T) {
	e := newEnv(t)
	e.perHour = 6
	var upgrades, missing []int64
	for index := range 4 {
		id := e.albumIn(t, fmt.Sprintf("Upgrade %d", index), true, 1)
		if err := library.NewDesired(e.store).SetAlbumState(t.Context(), id, "UPGRADABLE", 1); err != nil {
			t.Fatal(err)
		}
		upgrades = append(upgrades, id)
		missing = append(missing, e.albumIn(t, fmt.Sprintf("Missing %d", index), true, 2))
	}
	e.planPass(t)
	e.shares = []plan.LibraryShare{{CategoryID: 1, Upgrade: 1000}, {CategoryID: 2, New: 1000, Gap: 1000}}

	run(t, e.huntJob())
	count := func(of []int64) int {
		found := 0
		for _, id := range e.searched {
			if slices.Contains(of, id) {
				found++
			}
		}
		return found
	}
	if got := [2]int{count(upgrades), count(missing)}; got != [2]int{2, 4} {
		t.Errorf("searches in the upgrading and the missing library = %v, want [2 4]", got)
	}
}

// With every download queue full the hunt searches nothing, and stops the run that fills them.
func TestHuntPausesWhileTheDownloadQueuesAreFull(t *testing.T) {
	e := newEnv(t)
	e.perHour = 8
	for _, title := range []string{"A", "B", "C"} {
		e.album(t, title, true)
	}
	e.planPass(t)
	room := 0
	hunt := plan.NewHuntJob(plan.HuntConfig{
		Hunt: library.NewHunt(e.store), Clock: e.clock, Logger: slog.New(slog.DiscardHandler),
		PerHour:    func(context.Context) (int, error) { return e.perHour, nil },
		QueuesFull: func(context.Context) (bool, error) { return len(e.searched) >= room, nil },
		Search: func(ctx context.Context, itemID int64) (plan.Outcome, error) {
			e.searched = append(e.searched, itemID)
			return plan.OutcomeSearched, library.NewDesired(e.store).RecordSearched(ctx, itemID, e.clock.Now().Unix())
		},
	})
	run(t, hunt)
	if len(e.searched) != 0 {
		t.Fatalf("searched %d with the queues full, want none", len(e.searched))
	}
	room = 2
	run(t, hunt)
	if len(e.searched) != 2 {
		t.Fatalf("searched %d, want the 2 there was room for", len(e.searched))
	}
	room = 10
	run(t, hunt)
	if len(e.searched) != 3 {
		t.Fatalf("searched %d in all, want the third once there is room: nothing was put off", len(e.searched))
	}
}

// An upgrade waits for the item's own oldest file: neither a newer file beside it nor one elsewhere in the work delays it.
func TestPlannerHoldsAnUpgradeOnlyUntilTheItemsOldestFileIsOldEnough(t *testing.T) {
	e := newEnv(t)
	id := e.upgradable(t, "Up")
	now := e.clock.Now().Unix()
	day := int64(24 * 60 * 60)
	err := e.store.Write(t.Context(), store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		for _, statement := range []string{
			fmt.Sprintf(`INSERT INTO media_object (id, size_bytes, quick_hash, first_seen_at) VALUES (1, 1, 'a', %[1]d), (2, 1, 'b', %[1]d), (3, 1, 'c', %[1]d)`, now),
			fmt.Sprintf(`INSERT INTO desired_item_file (desired_item_id, media_object_id, role, media_ref, added_at) VALUES (%d, 1, 'primary', 'a', %d), (%d, 2, 'primary', 'b', %d), (%d, 3, 'original', 'a', 1)`, id, now-2*day, id, now, id),
			fmt.Sprintf(`INSERT INTO work_arrival (work_id, arrived_at) SELECT work_id, %d FROM desired_item WHERE id = %d`, now, id),
		} {
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	e.planPass(t)
	entry, found, err := library.NewHunt(e.store).Entry(t.Context(), id)
	if err != nil || !found {
		t.Fatalf("entry: %v, found %t", err, found)
	}
	// The pass states no minimum age, so the item is due from its oldest primary file on.
	if entry.EligibleAfter != now-2*day {
		t.Errorf("eligible after %d, want the oldest file's arrival %d (now %d)", entry.EligibleAfter, now-2*day, now)
	}
}
