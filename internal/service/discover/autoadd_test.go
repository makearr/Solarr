package discover_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/service/discover"
)

type autoPool struct {
	items []library.PoolRecommendation
	// byList, when set, answers each list its own items instead of `items`.
	byList   map[string][]library.PoolRecommendation
	recorded []library.AutoAddRecord
	today    int64
	before   map[string]bool
	// paged makes List honour the limit and the cursor, as the real pool does: items carry descending ids.
	paged bool
	// counting makes AutoAddedSince include what was recorded, as the real store does.
	counting bool
	keyReads int
	// spentByType is what one row added in the last day; asked records what was listed.
	spentByType int64
	asked       []library.RecommendationQuery
	mu          sync.Mutex
}

func (p *autoPool) List(_ context.Context, query library.RecommendationQuery) ([]library.PoolRecommendation, error) {
	p.asked = append(p.asked, query)
	if p.byList != nil {
		return p.byList[query.Type], nil
	}
	if !p.paged {
		return p.items, nil
	}
	var page []library.PoolRecommendation
	for _, item := range p.items {
		if query.After != nil && item.ID >= query.After.ID {
			continue
		}
		page = append(page, item)
		if int64(len(page)) == query.Limit {
			break
		}
	}
	return page, nil
}
func (p *autoPool) RecordAutoAdd(_ context.Context, record library.AutoAddRecord) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.recorded = append(p.recorded, record)
	return nil
}
func (p *autoPool) AutoAddedSince(context.Context, int64, int64) (int64, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.counting {
		return p.today + int64(len(p.recorded)), nil
	}
	return p.today, nil
}
func (p *autoPool) AutoAddedOfTypeSince(context.Context, int64, string, int64) (int64, error) {
	return p.spentByType, nil
}
func (p *autoPool) AutoAddedKeys(context.Context, int64) (map[string]bool, error) {
	p.keyReads++
	keys := map[string]bool{}
	for id, was := range p.before {
		if was {
			keys[library.AutoAddKey("movie", "tmdb:movie", id)] = true
		}
	}
	return keys, nil
}

type adder struct {
	media.Adding
	requests []media.AddRequest
}

func (a *adder) AddWork(_ context.Context, request media.AddRequest) (media.AddResult, error) {
	a.requests = append(a.requests, request)
	return media.AddResult{WorkID: int64(len(a.requests))}, nil
}

func pooled(id string, rating float64, votes int64, genres ...string) library.PoolRecommendation {
	return library.PoolRecommendation{PoolItem: library.PoolItem{
		Kind: "movie", Provider: "tmdb:movie", ExternalID: id, Title: "Film " + id, Rating: rating, Votes: votes, OriginalLanguage: "en", Genres: genres,
	}}
}

func autoFixture(items ...library.PoolRecommendation) (discover.Service, *autoPool, *adder, config) {
	store, add := &autoPool{items: items, before: map[string]bool{}}, &adder{}
	c := enabledLibrary(10, "trending")
	c.libraries[0].MinRating, c.libraries[0].MinVotes, c.libraries[0].AutoAddPerDay = 7, 100, 2
	c.libraries[0].AutoAdd = true
	m := &module{feeds: []media.RecommendationFeed{{Type: media.RecommendTrending, Kind: "movie", Source: "Example", HasRating: true}}}
	svc := service(c, &pool{}, m, judge{})
	svc.AutoAdd = &discover.AutoAdd{Pool: store, Adders: func(string) (media.Adding, bool) { return add, true }}
	return svc, store, add, c
}

func ids(requests []media.AddRequest) []string {
	var out []string
	for _, request := range requests {
		out = append(out, request.ExternalID)
	}
	return out
}

func TestAutoAddNeedsBothGatesAndStopsAtTheDailyCeiling(t *testing.T) {
	svc, pool, add, _ := autoFixture(
		pooled("low", 6.5, 5000), pooled("few", 8, 20), pooled("a", 8, 500), pooled("b", 7.5, 900), pooled("c", 9, 9000),
	)
	if err := svc.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"c", "a"}; !reflect.DeepEqual(ids(add.requests), want) {
		t.Errorf("added %v, want %v", ids(add.requests), want)
	}
	if len(pool.recorded) != 2 || pool.recorded[0].ExternalID != "c" || pool.recorded[0].WorkID != 1 {
		t.Errorf("recorded %+v", pool.recorded)
	}
	if !add.requests[0].Monitored || add.requests[0].Search {
		t.Errorf("request %+v: want monitored, no search", add.requests[0])
	}
}

func TestAutoAddCountsWhatWasAddedToday(t *testing.T) {
	svc, pool, add, _ := autoFixture(pooled("a", 8, 500), pooled("b", 8, 500))
	pool.today = 1
	if err := svc.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"a"}; !reflect.DeepEqual(ids(add.requests), want) {
		t.Errorf("added %v, want %v", ids(add.requests), want)
	}
}

func TestAutoAddSkipsTheRatingGateForAFeedWithoutRatings(t *testing.T) {
	svc, _, add, _ := autoFixture(pooled("unrated", 0, 500), pooled("fewvotes", 0, 5))
	svc.Sources = sources{&module{feeds: []media.RecommendationFeed{{Type: media.RecommendTrending, Kind: "movie", Source: "Example"}}}}
	if err := svc.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"unrated"}; !reflect.DeepEqual(ids(add.requests), want) {
		t.Errorf("added %v, want %v", ids(add.requests), want)
	}
}

func TestAutoAddNeverAddsWhatItAddedBeforeOrAnExcludedGenre(t *testing.T) {
	svc, pool, add, c := autoFixture(pooled("again", 8, 500), pooled("gory", 8, 500, "Horror"), pooled("fine", 8, 500, "Drama"))
	pool.before["again"] = true
	c.libraries[0].ExcludeGenres = []string{"horror"}
	svc.Config = c
	if err := svc.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"fine"}; !reflect.DeepEqual(ids(add.requests), want) {
		t.Errorf("added %v, want %v", ids(add.requests), want)
	}
}

func TestAutoAddSearchesOnlyWhenAskedAndAllowed(t *testing.T) {
	for _, test := range []struct {
		name    string
		search  bool
		allowed func() bool
		want    bool
	}{
		{"asked and allowed", true, func() bool { return true }, true},
		{"asked, mode stops searches", true, func() bool { return false }, false},
		{"not asked", false, nil, false},
	} {
		svc, _, add, c := autoFixture(pooled("a", 8, 500))
		c.libraries[0].AutoAddSearch = test.search
		svc.Config = c
		svc.AutoAdd.SearchAllowed = test.allowed
		if err := svc.Run(t.Context(), jobs.Job{}); err != nil {
			t.Fatal(err)
		}
		if len(add.requests) != 1 || add.requests[0].Search != test.want {
			t.Errorf("%s: requests %+v, want search=%v", test.name, add.requests, test.want)
		}
	}
}

func TestAutoAddPreviewNamesEveryReasonAndAddsNothing(t *testing.T) {
	svc, pool, add, c := autoFixture(pooled("ok", 8, 500), pooled("weak", 5, 10, "Drama"))
	preview, err := svc.AutoAddPreview(t.Context(), c.libraries[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(add.requests) != 0 || len(pool.recorded) != 0 {
		t.Fatalf("preview wrote: %+v %+v", add.requests, pool.recorded)
	}
	want := []discover.Rejection{{Reason: discover.ReasonBelowRating, Value: "5.0"}, {Reason: discover.ReasonBelowVotes, Value: "10"}}
	if len(preview) != 2 || !preview[0].Decision.Admitted || !reflect.DeepEqual(preview[1].Decision.Rejections, want) {
		t.Errorf("preview = %+v", preview)
	}
}

func TestAutoAddMergesEveryEnabledListAndTakesTheBestRatedFirst(t *testing.T) {
	svc, pool, add, c := autoFixture()
	c.libraries[0].Types = []settings.DiscoverTypeSetting{
		{Type: "trending", Enabled: true, Amount: 20}, {Type: "classics", Enabled: true, Amount: 20}, {Type: "upcoming", Enabled: false, Amount: 20},
	}
	svc.Config = c
	pool.byList = map[string][]library.PoolRecommendation{
		"trending": {pooled("popular", 7.2, 8000), pooled("shared", 8.1, 400)},
		"classics": {pooled("best", 9.1, 700), pooled("shared", 8.1, 400), pooled("tie", 8.1, 900)},
		"upcoming": {pooled("hidden", 9.9, 9000)},
	}
	if err := svc.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"best", "tie"}; !reflect.DeepEqual(ids(add.requests), want) {
		t.Errorf("added %v, want %v: best rated first, votes breaking the tie, the disabled list left out", ids(add.requests), want)
	}
	preview, err := svc.AutoAddPreview(t.Context(), c.libraries[0])
	if err != nil {
		t.Fatal(err)
	}
	var previewed []string
	for _, item := range preview {
		if item.Decision.Admitted {
			previewed = append(previewed, item.Item.ExternalID)
		}
	}
	if want := []string{"best", "tie"}; !reflect.DeepEqual(previewed, want) {
		t.Errorf("preview admits %v, want %v", previewed, want)
	}
}

// refusing is an adder that turns one external id away as invalid.
type refusing struct {
	adder
	refuse string
}

func (r *refusing) AddWork(ctx context.Context, request media.AddRequest) (media.AddResult, error) {
	if request.ExternalID == r.refuse {
		return media.AddResult{}, errors.Join(media.ErrInvalidAdd, errors.New("not addable"))
	}
	return r.adder.AddWork(ctx, request)
}

// A refused candidate spends none of the day's budget: the next one is added instead.
func TestAutoAddARefusedCandidateDoesNotSpendTheDailyBudget(t *testing.T) {
	svc, _, _, c := autoFixture(pooled("best", 9, 9000), pooled("next", 8, 900))
	c.libraries[0].AutoAddPerDay = 1
	taker := &refusing{refuse: "best"}
	svc.AutoAdd.Adders = func(string) (media.Adding, bool) { return taker, true }
	svc.Config = c
	if err := svc.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatal(err)
	}
	if got := ids(taker.requests); !reflect.DeepEqual(got, []string{"next"}) {
		t.Errorf("added %v, want the refused one skipped and the next one added", got)
	}
}

// A first page that fails every gate must not make the candidates behind it unreachable.
func TestAutoAddLooksPastAFirstPageNothingInPasses(t *testing.T) {
	var items []library.PoolRecommendation
	for i := 0; i < 205; i++ {
		item := pooled(fmt.Sprintf("weak%d", i), 3, 5000)
		item.ID = int64(1000 - i)
		items = append(items, item)
	}
	good := pooled("good", 9, 5000)
	good.ID = 1
	items = append(items, good)
	svc, pool, add, _ := autoFixture(items...)
	pool.paged = true
	if err := svc.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatal(err)
	}
	if got := ids(add.requests); !reflect.DeepEqual(got, []string{"good"}) {
		t.Errorf("added %v, want the eligible item behind the first 200", got)
	}
}

// slowAdder holds its first add until released, so a second run overlaps it.
type slowAdder struct {
	adder
	mu      sync.Mutex
	entered chan struct{}
	release chan struct{}
}

func (a *slowAdder) AddWork(ctx context.Context, request media.AddRequest) (media.AddResult, error) {
	a.mu.Lock()
	first := a.requests == nil
	a.mu.Unlock()
	if first {
		close(a.entered)
		<-a.release
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.adder.AddWork(ctx, request)
}

// Two refreshes of one library at the same time share one daily budget.
func TestAutoAddOverlappingRunsShareOneDailyBudget(t *testing.T) {
	svc, pool, _, c := autoFixture(pooled("a", 9, 9000), pooled("b", 8, 900))
	pool.counting = true
	c.libraries[0].AutoAddPerDay = 1
	slow := &slowAdder{entered: make(chan struct{}), release: make(chan struct{})}
	svc.AutoAdd.Adders = func(string) (media.Adding, bool) { return slow, true }
	svc.Config = c
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); _ = svc.Run(t.Context(), jobs.Job{}) }()
	}
	<-slow.entered
	time.Sleep(50 * time.Millisecond)
	close(slow.release)
	wg.Wait()
	if got := len(slow.requests); got != 1 {
		t.Errorf("added %d works across two overlapping runs, want the daily budget of 1", got)
	}
}

// A source that cannot state vote counts is not held to the votes gate for an item it gave none; a counted item still is.
func TestAutoAddSkipsTheVotesGateOnlyForASourceWithoutVoteCounts(t *testing.T) {
	svc, _, add, _ := autoFixture(pooled("uncounted", 8, 0), pooled("few", 8, 20))
	svc.Sources = sources{&module{feeds: []media.RecommendationFeed{{Type: media.RecommendTrending, Kind: "movie", Source: "Example", HasRating: true, NoVoteCounts: true}}}}
	if err := svc.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatal(err)
	}
	if got := ids(add.requests); !reflect.DeepEqual(got, []string{"uncounted"}) {
		t.Errorf("added %v, want the uncounted item only: 20 counted votes are still below the gate", got)
	}
}

// The record of what was auto-added before is read once for a whole pass, not once per candidate.
func TestAutoAddReadsWhatWasAddedBeforeOncePerPass(t *testing.T) {
	var items []library.PoolRecommendation
	for i := 0; i < 40; i++ {
		items = append(items, pooled(fmt.Sprintf("m%d", i), 8, 5000))
	}
	svc, pool, _, _ := autoFixture(items...)
	if _, err := svc.AutoAddPreview(t.Context(), svc.Config.(config).libraries[0]); err != nil {
		t.Fatal(err)
	}
	if pool.keyReads != 1 {
		t.Errorf("reads of the auto-added record = %d for 40 candidates, want 1", pool.keyReads)
	}
}

func TestAutoAddSkipsAKindTheLibrarySwitchedOff(t *testing.T) {
	svc, _, add, c := autoFixture(pooled("a", 8, 500))
	c.libraries[0].DisabledKinds = []string{"movie"}
	if err := svc.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatal(err)
	}
	if len(add.requests) != 0 {
		t.Errorf("added %v, want nothing of a kind that is off", ids(add.requests))
	}
}
