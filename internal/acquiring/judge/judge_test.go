package judge_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/acquiring/indexer"
	"github.com/makearr/Solarr/internal/acquiring/judge"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/score"
)

const webProfile = `{"quality_profile":"WEB 1080p","require":{"resolution":{"min":"720p","max":"1080p"}},"compare":["resolution","source","score"],"tiers":{"resolution":[["1080p"],["720p"]],"source":[["webdl"],["webrip"],["hdtv"]]}}`
const hdProfile = `{"quality_profile":"HD","require":{"resolution":{"min":"720p","max":"1080p"}},"compare":["resolution","source","score"],"tiers":{"resolution":[["1080p"],["720p"]],"source":[["hdtv"],["webdl"]]}}`

func profiles(t *testing.T, documents ...string) []judge.RankedProfile {
	t.Helper()
	var ranked []judge.RankedProfile
	for _, document := range documents {
		rules, err := score.Parse([]byte(document))
		if err != nil {
			t.Fatal(err)
		}
		ranked = append(ranked, judge.RankedProfile{Name: rules.Name, Rules: rules})
	}
	return ranked
}

func facts(resolution, source string) score.Facts {
	return score.Facts{File: score.FileFacts{Resolution: resolution, Source: source}}
}

func TestEvaluateInOrderPrefersWhatTheFirstProfileWants(t *testing.T) {
	ranked := profiles(t, webProfile, hdProfile)
	web := judge.EvaluateInOrder(ranked, facts("1080p", "webdl"), nil)
	hd := judge.EvaluateInOrder(ranked, facts("1080p", "hdtv"), nil)
	if web.Outcome != model.OutcomeAccept || hd.Outcome != model.OutcomeAccept {
		t.Fatalf("outcomes = %v, %v", web.Outcome, hd.Outcome)
	}
	if !judge.StrictlyBetter(web, hd) || judge.StrictlyBetter(hd, web) {
		t.Error("the release the first profile fits must beat one only a later profile accepts")
	}
	if tooSmall := judge.EvaluateInOrder(ranked, facts("480p", "hdtv"), nil); tooSmall.Outcome == model.OutcomeAccept {
		t.Error("480p is below every profile's minimum")
	}
}

func TestRevisionBreaksTiesOnlyAfterQuality(t *testing.T) {
	ranked := profiles(t, webProfile)
	original := judge.WithRevision(judge.EvaluateInOrder(ranked, facts("1080p", "webdl"), nil), 1, true)
	proper := judge.WithRevision(judge.EvaluateInOrder(ranked, facts("1080p", "webdl"), nil), 2, true)
	worseButProper := judge.WithRevision(judge.EvaluateInOrder(ranked, facts("720p", "webdl"), nil), 2, true)
	third := judge.WithRevision(judge.EvaluateInOrder(ranked, facts("1080p", "webdl"), nil), 3, true)
	if !judge.StrictlyBetter(third, proper) || judge.StrictlyBetter(proper, third) {
		t.Error("a later revision beats an earlier one")
	}
	if !judge.StrictlyBetter(proper, original) {
		t.Error("a proper beats the same quality")
	}
	if judge.StrictlyBetter(worseButProper, original) {
		t.Error("a proper never beats better quality")
	}
}

// With the tiers tied an upgrade must win by the profile's minimum score delta; a tier win needs no delta (Invariant 21).
func TestBeatsIncumbentNeedsTheMinimumDeltaOnATierTie(t *testing.T) {
	scored := func(delta float64) model.Decision {
		return model.Decision{Components: []model.ScoreComponent{{Rule: "r", Delta: delta}}}
	}
	for _, tc := range []struct {
		name               string
		candidate, current float64
		minDelta           float64
		want               bool
	}{
		{"a tie keeps the incumbent", 5, 5, 0, false},
		{"any gain with no minimum", 5.1, 5, 0, true},
		{"a gain below the minimum", 6, 5, 2, false},
		{"a gain at the minimum", 7, 5, 2, true},
		{"a loss", 4, 5, 0, false},
	} {
		if got := judge.BeatsIncumbent(scored(tc.candidate), scored(tc.current), tc.minDelta); got != tc.want {
			t.Errorf("%s: = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestFindsRankAcceptedFirstThenQualityThenDistance(t *testing.T) {
	ranked := profiles(t, webProfile)
	good := judge.Find{Raw: indexer.RawItem{Title: "good"}, Decision: judge.EvaluateInOrder(ranked, facts("1080p", "webdl"), nil)}
	lower := judge.Find{Raw: indexer.RawItem{Title: "lower"}, Decision: judge.EvaluateInOrder(ranked, facts("720p", "webdl"), nil)}
	rejected := judge.Find{Raw: indexer.RawItem{Title: "rejected"}, Decision: judge.EvaluateInOrder(ranked, facts("480p", "dvd"), nil)}
	finds := []judge.Find{rejected, lower, good}
	judge.SortBestFirst(finds)
	if finds[0].Raw.Title != "good" || finds[1].Raw.Title != "lower" || finds[2].Raw.Title != "rejected" {
		t.Errorf("order = %s, %s, %s", finds[0].Raw.Title, finds[1].Raw.Title, finds[2].Raw.Title)
	}
}

// Two equal releases go to the preferred indexer, the lower priority number (user, 2026-10-23); a better release
// from a less preferred indexer still wins.
func TestSortBestFirstBreaksTiesByIndexerPriority(t *testing.T) {
	accepted := model.Decision{Outcome: model.OutcomeAccept}
	preferred := judge.Find{Conn: judge.Conn{ID: 1, Priority: 10}, Raw: indexer.RawItem{Title: "preferred"}, Decision: accepted, Distance: 0.2}
	other := judge.Find{Conn: judge.Conn{ID: 2, Priority: 25}, Raw: indexer.RawItem{Title: "other"}, Decision: accepted, Distance: 0.2}
	closer := judge.Find{Conn: judge.Conn{ID: 3, Priority: 50}, Raw: indexer.RawItem{Title: "closer"}, Decision: accepted}
	finds := []judge.Find{other, preferred, closer}
	judge.SortBestFirst(finds)
	if finds[0].Raw.Title != "closer" || finds[1].Raw.Title != "preferred" || finds[2].Raw.Title != "other" {
		t.Errorf("order = %s, %s, %s; want closer, preferred, other", finds[0].Raw.Title, finds[1].Raw.Title, finds[2].Raw.Title)
	}
}

func TestDuplicatesAcrossIndexersKeepTheFirst(t *testing.T) {
	a := judge.Find{Conn: judge.Conn{ID: 1}, Raw: indexer.RawItem{Title: "Show.S01E01.1080p", SizeBytes: 1000}}
	b := judge.Find{Conn: judge.Conn{ID: 2}, Raw: indexer.RawItem{Title: "show s01e01 1080p", SizeBytes: 1005}}
	c := judge.Find{Conn: judge.Conn{ID: 2}, Raw: indexer.RawItem{Title: "Show.S01E01.1080p", SizeBytes: 5000}}
	kept := judge.WithoutCrossIndexerDuplicates([]judge.Find{a, b, c})
	if len(kept) != 2 || kept[0].Conn.ID != 1 || kept[1].Raw.SizeBytes != 5000 {
		t.Errorf("kept = %+v", kept)
	}
}

func TestProtocolDelayDefersTheOtherProtocolInsideTheWindow(t *testing.T) {
	now := time.Date(2026, 10, 2, 12, 0, 0, 0, time.UTC)
	accepted := model.Decision{Outcome: model.OutcomeAccept}
	finds := []judge.Find{
		{Conn: judge.Conn{Impl: "newznab"}, Raw: indexer.RawItem{PublishedAt: now.Add(-time.Hour)}, Decision: accepted},
		{Conn: judge.Conn{Impl: "torznab"}, Raw: indexer.RawItem{PublishedAt: now.Add(-time.Hour)}, Decision: accepted},
		{Conn: judge.Conn{Impl: "torznab"}, Raw: indexer.RawItem{PublishedAt: now.Add(-5 * time.Hour)}, Decision: accepted},
	}
	judge.ProtocolDelay{Preferred: "usenet", Window: 3 * time.Hour, Now: now}.Apply(finds)
	if finds[0].Decision.Outcome != model.OutcomeAccept || finds[1].Decision.Outcome != model.OutcomeDefer || finds[2].Decision.Outcome != model.OutcomeAccept {
		t.Errorf("outcomes = %v %v %v", finds[0].Decision.Outcome, finds[1].Decision.Outcome, finds[2].Decision.Outcome)
	}
}

type fakeSearcher struct {
	items []indexer.RawItem
	err   error
	seen  []indexer.SearchRequest
}

func (f *fakeSearcher) Search(_ context.Context, request indexer.SearchRequest) ([]indexer.RawItem, error) {
	f.seen = append(f.seen, request)
	return f.items, f.err
}

func TestAskSkipsQueriesAnIndexerCannotTakeAndDeduplicatesByGUID(t *testing.T) {
	capable := &fakeSearcher{items: []indexer.RawItem{{GUID: "a"}, {GUID: "b"}}}
	limited := &fakeSearcher{items: []indexer.RawItem{{GUID: "c"}}}
	conns := []judge.Conn{
		{ID: 1, Client: capable, Params: map[string][]string{"tvsearch": {"q", "tvdbid", "season", "ep"}}},
		{ID: 2, Client: limited, Params: map[string][]string{"tvsearch": {"q"}}},
	}
	queries := []judge.Query{
		{Function: "tvsearch", Extra: map[string]string{"tvdbid": "1"}, Needs: []string{"tvdbid"}},
		{Function: "tvsearch", Text: "show s01"},
	}
	answers, err := judge.AskEveryIndexer(t.Context(), conns, queries, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if len(capable.seen) != 2 || len(limited.seen) != 1 || limited.seen[0].Query != "show s01" {
		t.Errorf("requests: capable %d, limited %+v", len(capable.seen), limited.seen)
	}
	if len(answers[0].Raws) != 2 {
		t.Errorf("a release listed by both queries is one: %+v", answers[0].Raws)
	}
}

// An indexer without TVDB ids is asked by text even though another found the season by id (found live 2026-10-21:
// The Pirate Bay was never asked for TV while NZBgeek answered); one that found stops widening.
func TestAskThroughTiersWidensEachIndexerOnItsOwn(t *testing.T) {
	byID := &fakeSearcher{items: []indexer.RawItem{{GUID: "id-1"}}}
	textOnly := &fakeSearcher{items: []indexer.RawItem{{GUID: "text-1"}}}
	empty := &fakeSearcher{}
	conns := []judge.Conn{
		{ID: 1, Client: byID, Params: map[string][]string{"tvsearch": {"q", "tvdbid", "season"}}},
		{ID: 2, Client: textOnly, Params: map[string][]string{"tvsearch": {"q", "season"}}},
		{ID: 3, Client: empty, Params: map[string][]string{"tvsearch": {"q", "tvdbid", "season"}}},
	}
	tiers := [][]judge.Query{
		{{Function: "tvsearch", Extra: map[string]string{"tvdbid": "1", "season": "1"}, Needs: []string{"tvdbid", "season"}}},
		{{Function: "search", Text: "show s01"}},
	}
	walk, err := judge.AskThroughTiers(t.Context(), conns, tiers, time.Second, func(conn judge.Conn, raws []indexer.RawItem) ([]judge.Find, error) {
		finds := make([]judge.Find, len(raws))
		for index, raw := range raws {
			finds[index] = judge.Find{Conn: conn, Raw: raw}
		}
		return finds, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var guids []string
	for _, find := range walk.Finds {
		guids = append(guids, find.Raw.GUID)
	}
	if !slices.Equal(guids, []string{"id-1", "text-1"}) || walk.TierUsed == nil || *walk.TierUsed != 0 {
		t.Errorf("finds = %v, tier used = %v", guids, walk.TierUsed)
	}
	asked := []int{len(byID.seen), len(textOnly.seen), len(empty.seen)}
	if !slices.Equal(asked, []int{1, 1, 2}) || textOnly.seen[0].Query != "show s01" {
		t.Errorf("requests per indexer = %v (want 1, 1, 2), text-only asked %+v", asked, textOnly.seen)
	}
}

// An indexer whose capabilities were never read is not asked, and the search says so instead of dropping it silently.
func TestAskThroughTiersReportsAnIndexerItCannotRead(t *testing.T) {
	asked := &fakeSearcher{items: []indexer.RawItem{{GUID: "a"}}}
	unread := &fakeSearcher{items: []indexer.RawItem{{GUID: "b"}}}
	conns := []judge.Conn{{ID: 1, Name: "Good", Client: asked}, {ID: 2, Name: "Dead", Client: unread, Unreadable: "capabilities unread"}}
	tiers := [][]judge.Query{{{Function: "search", Text: "show"}}}
	walk, err := judge.AskThroughTiers(t.Context(), conns, tiers, time.Second, func(conn judge.Conn, _ []indexer.RawItem) ([]judge.Find, error) {
		return []judge.Find{{Conn: conn, Raw: indexer.RawItem{GUID: "found"}}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []judge.IndexerError{{IndexerID: 2, IndexerName: "Dead", Error: "capabilities unread"}}
	if !slices.Equal(walk.IndexerErrors, want) || len(unread.seen) != 0 || len(asked.seen) != 1 {
		t.Errorf("errors = %+v, unread asked %d times, good asked %d times", walk.IndexerErrors, len(unread.seen), len(asked.seen))
	}
}

// limitRecorder answers nothing and remembers the limit each query asked with.
type limitRecorder struct{ limits []int }

func (r *limitRecorder) Search(_ context.Context, request indexer.SearchRequest) ([]indexer.RawItem, error) {
	r.limits = append(r.limits, request.Limit)
	return nil, nil
}

// A query asks for as many results as it names, and a query that names none for a hundred.
func TestAskSendsEachQuerysOwnLimit(t *testing.T) {
	recorder := &limitRecorder{}
	queries := []judge.Query{{Function: "music", Text: "a", Limit: 20}, {Function: "tvsearch", Text: "b"}}
	if _, err := judge.AskEveryIndexer(t.Context(), []judge.Conn{{ID: 1, Client: recorder}}, queries, time.Minute); err != nil {
		t.Fatalf("AskEveryIndexer: %v", err)
	}
	if want := []int{20, 100}; len(recorder.limits) != 2 || recorder.limits[0] != want[0] || recorder.limits[1] != want[1] {
		t.Errorf("limits asked = %v, want %v", recorder.limits, want)
	}
}

// Two indexers' listings of one release are one row however each punctuates the name; different words stay apart.
func TestDuplicatesAcrossIndexersIgnorePunctuationNotWords(t *testing.T) {
	find := func(indexerID int64, title string) judge.Find {
		return judge.Find{Conn: judge.Conn{ID: indexerID}, Raw: indexer.RawItem{Title: title, SizeBytes: 1000}}
	}
	kept := judge.WithoutCrossIndexerDuplicates([]judge.Find{
		find(1, "An Artist - Salt & Stone (2020) FLAC"),
		find(2, "An.Artist-Salt.and.Stone.2020.FLAC"),
		find(2, "An Artist - Saltand Stone (2020) FLAC"),
		find(2, "An Artist - Don't Stop (2020) FLAC"),
		find(1, "An Artist - Dont Stop (2020) FLAC"),
	})
	var titles []string
	for _, find := range kept {
		titles = append(titles, find.Raw.Title)
	}
	want := []string{
		"An Artist - Salt & Stone (2020) FLAC", "An Artist - Saltand Stone (2020) FLAC", "An Artist - Don't Stop (2020) FLAC",
	}
	if len(titles) != len(want) || titles[0] != want[0] || titles[1] != want[1] || titles[2] != want[2] {
		t.Errorf("kept = %q\nwant %q", titles, want)
	}
}

func TestStrictlyBetterRefusesATieInTheTiersAndInTheScore(t *testing.T) {
	ranked := profiles(t, webProfile)
	same := func() model.Decision { return judge.EvaluateInOrder(ranked, facts("1080p", "webdl"), nil) }
	if judge.StrictlyBetter(same(), same()) {
		t.Error("equal tiers and equal scores counted as an upgrade")
	}
	higher := same()
	higher.Components = append(higher.Components, model.ScoreComponent{Rule: "r", Delta: 1})
	if !judge.StrictlyBetter(higher, same()) || judge.StrictlyBetter(same(), higher) {
		t.Error("equal tiers: only the higher score should win")
	}
}

// One indexer listing a release twice (two posts, same name and size) is one row.
func TestDuplicatesFromOneIndexerKeepTheFirst(t *testing.T) {
	find := func(guid string) judge.Find {
		return judge.Find{Conn: judge.Conn{ID: 1}, Raw: indexer.RawItem{GUID: guid, Title: "Show.S01E01.1080p", SizeBytes: 1000}}
	}
	kept := judge.WithoutCrossIndexerDuplicates([]judge.Find{find("a"), find("b")})
	if len(kept) != 1 || kept[0].Raw.GUID != "a" {
		t.Errorf("kept = %+v", kept)
	}
}

// gatedSearcher answers when released and gives up when the context it was handed ends.
type gatedSearcher struct {
	started, release chan struct{}
	items            []indexer.RawItem
	once             sync.Once
}

func (g *gatedSearcher) Search(ctx context.Context, _ indexer.SearchRequest) ([]indexer.RawItem, error) {
	g.once.Do(func() { close(g.started) })
	select {
	case <-g.release:
		return g.items, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// A search that shares an indexer request with another is not cancelled when the other is (RACE-4).
func TestAskEveryIndexerSharedRequestOutlivesTheCallerThatStartedIt(t *testing.T) {
	searcher := &gatedSearcher{started: make(chan struct{}), release: make(chan struct{}), items: []indexer.RawItem{{GUID: "a"}}}
	conns := []judge.Conn{{ID: 91, Client: searcher}}
	queries := []judge.Query{{Function: "search", Text: "shared request"}}
	leaderCtx, cancelLeader := context.WithCancel(t.Context())
	leader := make(chan error, 1)
	go func() {
		_, err := judge.AskEveryIndexer(leaderCtx, conns, queries, time.Minute)
		leader <- err
	}()
	<-searcher.started
	joiner := make(chan judge.Answer, 1)
	go func() {
		answers, _ := judge.AskEveryIndexer(t.Context(), conns, queries, time.Minute)
		joiner <- answers[0]
	}()
	// Let the joiner reach the shared request before the leader goes.
	time.Sleep(100 * time.Millisecond)
	cancelLeader()
	if err := <-leader; !errors.Is(err, context.Canceled) {
		t.Fatalf("leader = %v, want its own cancellation", err)
	}
	close(searcher.release)
	if got := <-joiner; got.Err != nil || len(got.Raws) != 1 {
		t.Errorf("joined search = %+v, want the indexer's item and no error", got)
	}
}

func TestAskEveryIndexerKeepsEachReleaseWithoutAGUID(t *testing.T) {
	searcher := &fakeSearcher{items: []indexer.RawItem{{Title: "one", Link: "l1"}, {Title: "two", Link: "l2"}, {Title: "one", Link: "l1"}}}
	answers, err := judge.AskEveryIndexer(t.Context(), []judge.Conn{{ID: 92, Client: searcher}}, []judge.Query{{Function: "search", Text: "no guids"}}, time.Second)
	if err != nil || len(answers[0].Raws) != 2 {
		t.Fatalf("answer = %+v, %v; want the two distinct releases", answers[0].Raws, err)
	}
}

// pagedSearcher answers full pages of distinct releases, as a Newznab season search does.
type pagedSearcher struct {
	pageSize int
	seen     []indexer.SearchRequest
}

func (p *pagedSearcher) Search(_ context.Context, request indexer.SearchRequest) ([]indexer.RawItem, error) {
	p.seen = append(p.seen, request)
	items := make([]indexer.RawItem, p.pageSize)
	for i := range items {
		items[i] = indexer.RawItem{GUID: fmt.Sprint("r", request.Offset+i)}
	}
	return items, nil
}

// SRCH-4: a full page asks for the next, up to three, and a request for one episode or a short page stops at the first.
func TestAskPagesAFullPageButNotAnEpisodeOrAShortPage(t *testing.T) {
	season := judge.Query{Function: "tvsearch", Extra: map[string]string{"season": "1"}}
	episode := judge.Query{Function: "tvsearch", Extra: map[string]string{"season": "1", "ep": "3"}}
	for name, tc := range map[string]struct {
		query    judge.Query
		pageSize int
		offsets  []int
	}{
		"full pages":  {season, 100, []int{0, 100, 200}},
		"short page":  {season, 40, []int{0}},
		"one episode": {episode, 100, []int{0}},
	} {
		searcher := &pagedSearcher{pageSize: tc.pageSize}
		if _, err := judge.AskEveryIndexer(t.Context(), []judge.Conn{{ID: 1, Client: searcher}}, []judge.Query{tc.query}, time.Second); err != nil {
			t.Fatal(err)
		}
		var offsets []int
		for _, request := range searcher.seen {
			offsets = append(offsets, request.Offset)
		}
		if !slices.Equal(offsets, tc.offsets) {
			t.Errorf("%s: offsets = %v, want %v", name, offsets, tc.offsets)
		}
	}
}

func TestEvaluateInOrderRefusesAReleaseInALanguageTheLibraryDoesNotWantWithAStructuredReason(t *testing.T) {
	ranked := profiles(t, webProfile)
	policy := &score.LanguagePolicy{AudioRequired: []string{"en"}}
	withLanguage := func(languages ...string) score.Facts {
		f := facts("1080p", "webdl")
		f.File.AudioLanguages = languages
		return f
	}
	refused := judge.EvaluateInOrder(ranked, withLanguage("de"), policy)
	if refused.Outcome != model.OutcomeReject || len(refused.Rejections) != 1 || refused.Rejections[0].Field != "audio_language" {
		t.Fatalf("a release in another language is refused by the language gate: %+v", refused)
	}
	if kept := judge.EvaluateInOrder(ranked, withLanguage("en"), policy); kept.Outcome != model.OutcomeAccept {
		t.Errorf("a release in the wanted language is kept: %+v", kept)
	}
	if said := judge.EvaluateInOrder(ranked, withLanguage(), policy); said.Outcome != model.OutcomeDefer {
		t.Errorf("a release that names no language is deferred, not refused: %+v", said)
	}
	if free := judge.EvaluateInOrder(ranked, withLanguage("de"), nil); free.Outcome != model.OutcomeAccept {
		t.Errorf("a library without a language profile refuses nothing for language: %+v", free)
	}
}

// Of one release listed twice the listing that can be grabbed is kept: the preferred indexer's may have no seeders, or be
// waiting for its protocol.
func TestDuplicatesPreferTheListingThatCanBeGrabbed(t *testing.T) {
	find := func(indexerID int64, outcome model.Outcome) judge.Find {
		return judge.Find{
			Conn: judge.Conn{ID: indexerID}, Raw: indexer.RawItem{Title: "Show.S01E01", SizeBytes: 1000}, Decision: model.Decision{Outcome: outcome},
		}
	}
	for _, tc := range []struct {
		first, second model.Outcome
		want          int64
	}{
		{model.OutcomeReject, model.OutcomeAccept, 2},
		{model.OutcomeDefer, model.OutcomeAccept, 2},
		{model.OutcomeAccept, model.OutcomeAccept, 1},
		{model.OutcomeAccept, model.OutcomeReject, 1},
		{model.OutcomeReject, model.OutcomeReject, 1},
	} {
		kept := judge.WithoutCrossIndexerDuplicates([]judge.Find{find(1, tc.first), find(2, tc.second)})
		if len(kept) != 1 || kept[0].Conn.ID != tc.want {
			t.Errorf("%v then %v: kept %+v, want indexer %d", tc.first, tc.second, kept, tc.want)
		}
	}
}

// fullPages answers the same full page whatever the offset, counting the requests.
type fullPages struct {
	asked *int
	err   error
}

func (f fullPages) Search(_ context.Context, request indexer.SearchRequest) ([]indexer.RawItem, error) {
	*f.asked++
	items := make([]indexer.RawItem, request.Limit)
	for index := range items {
		items[index].GUID = strconv.Itoa(index)
	}
	return items, f.err
}

type onePage struct{ fullPages }

func (onePage) OnePage() {}

func TestAskEveryIndexer_ReadsNoPageThatHoldsNothingNew(t *testing.T) {
	for name, tc := range map[string]struct {
		client func(asked *int) judge.Searcher
		asked  int
		fails  bool
	}{
		"an indexer that ignores the offset is asked twice": {func(asked *int) judge.Searcher { return fullPages{asked: asked} }, 2, false},
		"an indexer without pages is asked once":            {func(asked *int) judge.Searcher { return onePage{fullPages{asked: asked}} }, 1, false},
		"what came with an error is kept": {func(asked *int) judge.Searcher {
			return fullPages{asked: asked, err: errors.New("one path failed")}
		}, 1, true},
	} {
		asked := 0
		answers, err := judge.AskEveryIndexer(t.Context(), []judge.Conn{{ID: 77, Client: tc.client(&asked)}}, []judge.Query{{Function: "search", Text: name}}, time.Minute)
		if err != nil || asked != tc.asked || len(answers[0].Raws) != 100 || (answers[0].Err != nil) != tc.fails {
			t.Errorf("%s: asked %d times, %d releases, %v, %v", name, asked, len(answers[0].Raws), answers[0].Err, err)
		}
	}
}

func TestEvaluateInOrderNamesTheProfileAReleaseFits(t *testing.T) {
	ranked := profiles(t, webProfile, hdProfile)
	ranked[0].ID, ranked[1].ID = 11, 12
	profileOf := func(release score.Facts) int64 {
		for _, component := range judge.EvaluateInOrder(ranked, release, nil).Components {
			if component.ProfileID != 0 {
				return component.ProfileID
			}
		}
		return 0
	}
	// 720p web is accepted by a profile but is in neither one's first tiers.
	got := []int64{profileOf(facts("1080p", "webdl")), profileOf(facts("1080p", "hdtv")), profileOf(facts("720p", "webdl")), profileOf(facts("480p", "dvd"))}
	if want := []int64{11, 12, model.QualityProfileNone, 0}; !slices.Equal(got, want) {
		t.Errorf("profiles = %v, want %v", got, want)
	}
	ranked[0].ID, ranked[1].ID = 0, 0
	if got := profileOf(facts("720p", "webdl")); got != 0 {
		t.Errorf("a target without a profile names %d", got)
	}
}
