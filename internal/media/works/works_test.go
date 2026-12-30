package works_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/acquiring/judge"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/platform/clock"
)

type categories struct{}

func (categories) Category(id int64) (settings.Category, bool) {
	return settings.Category{ID: id}, id == 7
}
func (categories) ProfileFor(settings.Category, int64) int64 { return 30 }

type source struct {
	added   []works.Add
	held    map[string]int64
	heldErr error
}

func (s *source) Lookup(context.Context, media.AddLookup) ([]media.AddCandidate, error) {
	return []media.AddCandidate{{Provider: "p", ExternalID: "1"}, {Provider: "p", ExternalID: "2"}}, nil
}

func (s *source) Held(_ context.Context, _, externalID string) (int64, bool, error) {
	id, held := s.held[externalID]
	return id, held, s.heldErr
}

func (*source) Monitor() (string, string, func(string) bool) {
	return "all", "none", func(option string) bool { return slices.Contains([]string{"all", "future", "none"}, option) }
}

func (s *source) Add(_ context.Context, request works.Add) (media.AddResult, error) {
	s.added = append(s.added, request)
	return media.AddResult{WorkID: 9}, nil
}

func TestCatalog_ReadsTheDialogsChoicesTheSameForEveryType(t *testing.T) {
	added := &source{held: map[string]int64{"2": 44}}
	var allowed []string
	catalog := works.Catalog{Source: added, Categories: categories{}, DefaultProfileID: 1,
		AllowAgain: func(_ context.Context, provider, externalID string) error {
			allowed = append(allowed, provider+":"+externalID)
			return nil
		}}

	found, err := catalog.LookupWorks(t.Context(), media.AddLookup{Query: "an"})
	if err != nil || found[0].LibraryID != 0 || found[1].LibraryID != 44 {
		t.Errorf("found %+v, %v; want only the held one marked", found, err)
	}
	if _, err := catalog.LookupWorks(t.Context(), media.AddLookup{Query: "a"}); !errors.Is(err, media.ErrQueryTooShort) {
		t.Errorf("a one-letter query: %v", err)
	}

	own := int64(5)
	requests := []media.AddRequest{
		{CategoryID: 7, Provider: "p", ExternalID: "1", Monitored: true, UserID: 3},
		{CategoryID: 7, Provider: "p", ExternalID: "1", Monitored: true, Option: "future", ProfileID: &own},
		{CategoryID: 7, Provider: "p", ExternalID: "1", Monitored: false, Option: "future"},
	}
	for _, request := range requests {
		if _, err := catalog.AddWork(t.Context(), request); err != nil {
			t.Fatal(err)
		}
	}
	got := [][2]any{}
	for _, add := range added.added {
		got = append(got, [2]any{add.Option, add.ProfileID})
	}
	if want := [][2]any{{"all", int64(30)}, {"future", int64(5)}, {"none", int64(30)}}; !slices.Equal(got, want) {
		t.Errorf("options and profiles = %v, want %v", got, want)
	}
	if added.added[0].AddedBy == nil || *added.added[0].AddedBy != 3 || added.added[1].AddedBy != nil {
		t.Errorf("added by %v, %v", added.added[0].AddedBy, added.added[1].AddedBy)
	}
	if len(allowed) != 3 {
		t.Errorf("every add on purpose lifts an exclusion: %v", allowed)
	}
	if _, err := catalog.AddWork(t.Context(), media.AddRequest{CategoryID: 7, Monitored: true, Option: "pilot"}); !errors.Is(err, media.ErrInvalidAdd) {
		t.Errorf("an option the type lacks: %v", err)
	}
	if _, err := catalog.AddWork(t.Context(), media.AddRequest{CategoryID: 8, Monitored: true}); !errors.Is(err, media.ErrInvalidAdd) || len(added.added) != 3 {
		t.Errorf("a library that is not there: %v", err)
	}
}

func TestSearching_NarrowsToAPartOnlyForATypeThatReadsParts(t *testing.T) {
	whole := works.Searching{Name: "movie"}
	if _, err := whole.SearchWanted(t.Context(), media.WantedSearch{ItemID: 1, Part: "s1:e2"}); !errors.Is(err, media.ErrWholeItemOnly) {
		t.Errorf("a part of a movie: %v", err)
	}
	if _, err := whole.SearchWanted(t.Context(), media.WantedSearch{ItemID: 1, Terms: map[string]string{"artist": "x"}}); !errors.Is(err, media.ErrInvalidTerms) {
		t.Errorf("terms for a movie: %v", err)
	}
	refused := errors.New("not an episode")
	parted := works.Searching{Name: "tv", Part: func(string) (int, error) { return 0, refused }}
	if _, err := parted.SearchWanted(t.Context(), media.WantedSearch{ItemID: 1, Part: "x"}); !errors.Is(err, refused) {
		t.Errorf("a part the type cannot read: %v", err)
	}
	noIndexers := works.Searching{Name: "tv", Conns: func(context.Context) ([]judge.Conn, error) { return nil, nil }}
	if _, err := noIndexers.SearchWanted(t.Context(), media.WantedSearch{ItemID: 1}); !errors.Is(err, media.ErrNoIndexers) {
		t.Errorf("no indexer: %v", err)
	}
}

func TestRefreshJob_OneFailingNeverStopsTheRestAndIsMarked(t *testing.T) {
	noSource := errors.New("no source")
	var mu sync.Mutex
	var refreshed, marked []int64
	job := works.RefreshJob{
		Name: "movie", JobType: jobs.Type("movie.refresh"), NoSource: noSource, Clock: clock.NewFake(time.Unix(1_800_000_000, 0)),
		Due: func(context.Context) ([]library.RefreshCandidate, error) {
			return []library.RefreshCandidate{{WorkID: 1}, {WorkID: 2}, {WorkID: 3}}, nil
		},
		Refresh: func(_ context.Context, candidate library.RefreshCandidate) error {
			if candidate.WorkID == 2 {
				return noSource
			}
			mu.Lock()
			defer mu.Unlock()
			refreshed = append(refreshed, candidate.WorkID)
			return nil
		},
		MarkAttempt: func(_ context.Context, at time.Time, workID int64) error {
			if !at.Equal(time.Unix(1_800_000_000, 0)) {
				t.Errorf("a plain failure marked at %v", at)
			}
			mu.Lock()
			defer mu.Unlock()
			marked = append(marked, workID)
			return nil
		},
	}
	if err := job.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatal(err)
	}
	slices.Sort(refreshed)
	if !slices.Equal(refreshed, []int64{1, 3}) || !slices.Equal(marked, []int64{2}) {
		t.Errorf("refreshed %v, marked %v", refreshed, marked)
	}
}

func TestRefreshJob_ASourceOutageIsARetryAndNotAFailure(t *testing.T) {
	var marked []int64
	var markedAt time.Time
	now := time.Unix(1_800_000_000, 0)
	job := works.RefreshJob{
		Name: "book", JobType: jobs.Type("book.refresh"), Clock: clock.NewFake(now), Settled: 90 * 24 * time.Hour,
		Due: func(context.Context) ([]library.RefreshCandidate, error) {
			return []library.RefreshCandidate{{WorkID: 7}}, nil
		},
		Refresh: func(context.Context, library.RefreshCandidate) error {
			return fmt.Errorf("book: refresh skipped: %w", media.ErrSourceUnavailable)
		},
		MarkAttempt: func(_ context.Context, at time.Time, workID int64) error {
			markedAt = at
			marked = append(marked, workID)
			return nil
		},
	}
	err := job.Run(t.Context(), jobs.Job{})
	var failure *jobs.Error
	if !errors.As(err, &failure) || failure.Class != jobs.ClassRetryable || !errors.Is(err, media.ErrSourceUnavailable) {
		t.Errorf("the sweep after an outage: %v", err)
	}
	if !slices.Equal(marked, []int64{7}) {
		t.Errorf("marked %v", marked)
	}
	// Marked back so that the settled interval ends a day from now.
	if want := now.Add(24*time.Hour - 90*24*time.Hour); !markedAt.Equal(want) {
		t.Errorf("marked at %v, want %v", markedAt, want)
	}
}

type createdSource struct{ *source }

func (s createdSource) Add(ctx context.Context, request works.Add) (media.AddResult, error) {
	result, err := s.source.Add(ctx, request)
	result.Created = true
	return result, err
}

type overrideLog struct{ got [][2]int64 }

func (l *overrideLog) SetProfileOverrideForWork(_ context.Context, workID, profileID int64) error {
	l.got = append(l.got, [2]int64{workID, profileID})
	return nil
}

// A profile picked in the add dialog stays with the work beside the library's list (QUAL-6); the library's own default does not.
func TestCatalog_KeepsAProfileChosenOnPurposeAsTheWorksOverride(t *testing.T) {
	log := &overrideLog{}
	catalog := works.Catalog{Source: createdSource{&source{}}, Categories: categories{}, DefaultProfileID: 1, Overrides: log}
	own, libraryOwn := int64(5), int64(30)
	for _, profile := range []*int64{nil, &libraryOwn, &own} {
		if _, err := catalog.AddWork(t.Context(), media.AddRequest{CategoryID: 7, Provider: "p", ExternalID: "1", Monitored: true, ProfileID: profile}); err != nil {
			t.Fatal(err)
		}
	}
	if want := [][2]int64{{9, 5}}; !slices.Equal(log.got, want) {
		t.Errorf("overrides = %v, want %v", log.got, want)
	}
}

// A failed held-state read fails the lookup; it must not show the candidate as simply not held.
func TestCatalog_LookupFailsWhenHeldStateCannotBeRead(t *testing.T) {
	broken := &source{heldErr: errors.New("database busy")}
	catalog := works.Catalog{Source: broken, Categories: categories{}, DefaultProfileID: 1}
	if found, err := catalog.LookupWorks(t.Context(), media.AddLookup{Query: "an"}); err == nil {
		t.Errorf("LookupWorks = %+v, nil; want the read failure", found)
	}
}

// batchSource answers held works for a whole page and counts the questions.
type batchSource struct {
	*source
	asked int
}

func (b *batchSource) HeldWorks(_ context.Context, candidates []media.AddCandidate) (map[int]int64, error) {
	b.asked++
	out := map[int]int64{}
	for index, candidate := range candidates {
		if id, held := b.held[candidate.ExternalID]; held {
			out[index] = id
		}
	}
	return out, nil
}

// A page of candidates is decorated with one question to a source that can answer for the page.
func TestCatalog_LookupAsksAPageSourceOnceForAllCandidates(t *testing.T) {
	page := &batchSource{source: &source{held: map[string]int64{"2": 44}}}
	catalog := works.Catalog{Source: page, Categories: categories{}, DefaultProfileID: 1}
	found, err := catalog.LookupWorks(t.Context(), media.AddLookup{Query: "an"})
	if err != nil || page.asked != 1 || len(found) != 2 || found[0].LibraryID != 0 || found[1].LibraryID != 44 {
		t.Errorf("found %+v asked %d, %v; want 2 candidates, the second held as 44, one question", found, page.asked, err)
	}
}

// A candidate that may be held under several ids is answered by the first held one, with one read per provider.
func TestHeldByKeys_AsksOncePerProviderAndAnswersByCandidate(t *testing.T) {
	candidates := []media.AddCandidate{{Provider: "a", ExternalID: "1"}, {Provider: "a", ExternalID: "2"}, {Provider: "b", ExternalID: "3"}}
	asked := map[string]int{}
	keys := func(candidate media.AddCandidate) []works.Key {
		return []works.Key{{Provider: candidate.Provider, ExternalID: candidate.ExternalID}, {Provider: "alt", ExternalID: candidate.ExternalID}}
	}
	held, err := works.HeldByKeys(t.Context(), candidates, keys, func(provider string, _ []string) (map[string]int64, error) {
		asked[provider]++
		switch provider {
		case "a":
			return map[string]int64{"2": 20}, nil
		case "alt":
			return map[string]int64{"3": 30}, nil
		}
		return nil, nil
	})
	if err != nil || len(held) != 2 || held[1] != 20 || held[2] != 30 {
		t.Errorf("held = %v, %v; want candidate 1 as 20 and candidate 2 as 30", held, err)
	}
	if asked["a"] != 1 || asked["b"] != 1 || asked["alt"] != 1 {
		t.Errorf("questions per provider = %v, want one each", asked)
	}
}

// A sweep repeats while works it has not just read are due, and never for one that stays due.
func TestRefreshJob_RepeatsOnlyWhileOthersAreDue(t *testing.T) {
	for name, c := range map[string]struct {
		next []int64
		want int
	}{"others": {next: []int64{2}, want: 1}, "none": {}, "the same one": {next: []int64{1}}} {
		calls, again := 0, 0
		job := works.RefreshJob{
			Name: "test", Clock: clock.NewFakeAtEpoch(),
			Due: func(context.Context) ([]library.RefreshCandidate, error) {
				calls++
				if calls == 1 {
					return []library.RefreshCandidate{{WorkID: 1}}, nil
				}
				var due []library.RefreshCandidate
				for _, id := range c.next {
					due = append(due, library.RefreshCandidate{WorkID: id})
				}
				return due, nil
			},
			Refresh:     func(context.Context, library.RefreshCandidate) error { return nil },
			MarkAttempt: func(context.Context, time.Time, int64) error { return nil },
			Again:       func(context.Context) { again++ },
		}
		if err := job.Run(t.Context(), jobs.Job{}); err != nil || again != c.want {
			t.Errorf("%s: asked again %d times, %v; want %d", name, again, err, c.want)
		}
	}
}
