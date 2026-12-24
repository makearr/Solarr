package book_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/media/book"
	"github.com/makearr/Solarr/internal/metadata/podcast"
)

// scriptedShows answers per title; a title with a gate blocks its Search until the gate closes.
type scriptedShows struct {
	mu          sync.Mutex
	gates       map[string]chan struct{}
	searches    map[string]int
	feeds       int
	searchErrs  int
	feedErrs    int
	episodes    []podcast.Episode
	noSuchShows bool
}

func (s *scriptedShows) Search(ctx context.Context, title string, _ int) ([]podcast.Show, error) {
	s.mu.Lock()
	s.searches[title]++
	gate := s.gates[title]
	failing := s.searchErrs > 0
	if failing {
		s.searchErrs--
	}
	s.mu.Unlock()
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if failing {
		return nil, errors.New("directory down")
	}
	if s.noSuchShows {
		return nil, nil
	}
	return []podcast.Show{{ID: 7, Title: title, FeedURL: "https://feeds.example/" + title}}, nil
}

func (s *scriptedShows) ReadFeed(context.Context, string) (podcast.Feed, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.feeds++
	if s.feedErrs > 0 {
		s.feedErrs--
		return podcast.Feed{}, errors.New("feed down")
	}
	return podcast.Feed{Title: "t", Episodes: append([]podcast.Episode{{GUID: "g", Title: "One", Date: "2024-01-01"}}, s.episodes...)}, nil
}

func newScripted() *scriptedShows {
	return &scriptedShows{gates: map[string]chan struct{}{}, searches: map[string]int{}}
}

func TestShowCache_ASlowShowDoesNotBlockAnotherShowOrACacheHit(t *testing.T) {
	source := newScripted()
	source.gates["slow"] = make(chan struct{})
	cache := &book.ShowCache{Source: source}
	cache.For(t.Context(), "fast")

	started := make(chan struct{})
	go func() { close(started); cache.For(t.Context(), "slow") }()
	<-started
	time.Sleep(20 * time.Millisecond)

	done := make(chan struct{})
	go func() {
		cache.For(t.Context(), "fast")
		cache.For(t.Context(), "other")
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("a hit and another show waited for an unrelated provider call")
	}
	close(source.gates["slow"])
}

func TestShowCache_CallersForOneShowShareOneLookup(t *testing.T) {
	source := newScripted()
	source.gates["twin"] = make(chan struct{})
	cache := &book.ShowCache{Source: source}
	var wg sync.WaitGroup
	for range 5 {
		wg.Add(1)
		go func() { defer wg.Done(); cache.For(t.Context(), "twin") }()
	}
	time.Sleep(50 * time.Millisecond)
	close(source.gates["twin"])
	wg.Wait()
	if source.searches["twin"] != 1 || source.feeds != 1 {
		t.Errorf("searches %d feeds %d, want one each for five concurrent callers", source.searches["twin"], source.feeds)
	}
}

func TestShowCache_PastTheLimitOnlyTheLeastRecentlyUsedShowGoes(t *testing.T) {
	source := newScripted()
	cache := &book.ShowCache{Source: source}
	cache.For(t.Context(), "keeper")
	for i := range 520 {
		cache.For(t.Context(), fmt.Sprintf("show %d", i))
		cache.For(t.Context(), "keeper")
	}
	if source.searches["keeper"] != 1 {
		t.Errorf("the show used throughout was searched %d times, want 1", source.searches["keeper"])
	}
}

func TestShowCache_AFailedFeedIsRetriedAfterTheBackoffWithoutAskingTheDirectoryAgain(t *testing.T) {
	source := newScripted()
	source.feedErrs = 1
	now := time.Unix(1_700_000_000, 0)
	cache := &book.ShowCache{Source: source, Now: func() time.Time { return now }}
	first := cache.For(t.Context(), "pod")
	if book.ShowBook("pod", "", first, nil).Show == nil || source.feeds != 1 {
		t.Fatalf("first lookup: feeds %d", source.feeds)
	}
	cache.For(t.Context(), "pod")
	if source.feeds != 1 {
		t.Errorf("retried at once: %d feed reads", source.feeds)
	}
	now = now.Add(2 * time.Minute)
	known := cache.For(t.Context(), "pod")
	if source.feeds != 2 || source.searches["pod"] != 1 {
		t.Errorf("after the backoff: feeds %d searches %d, want 2 and 1", source.feeds, source.searches["pod"])
	}
	if got := book.ShowBook("pod", "", known, nil); len(got.Sources) != 3 {
		t.Errorf("sources %v, want the feed among them after the retry", got.Sources)
	}
}

func TestShowCache_AFailedSearchIsRetriedSoonButAnEmptyAnswerStaysADay(t *testing.T) {
	source := newScripted()
	source.searchErrs = 1
	now := time.Unix(1_700_000_000, 0)
	cache := &book.ShowCache{Source: source, Now: func() time.Time { return now }}
	cache.For(t.Context(), "pod")
	now = now.Add(2 * time.Minute)
	cache.For(t.Context(), "pod")
	if source.searches["pod"] != 2 {
		t.Fatalf("a failed search was asked %d times after the backoff, want 2", source.searches["pod"])
	}

	empty := newScripted()
	empty.noSuchShows = true
	cache = &book.ShowCache{Source: empty, Now: func() time.Time { return now }}
	cache.For(t.Context(), "nobody")
	now = now.Add(2 * time.Minute)
	cache.For(t.Context(), "nobody")
	if empty.searches["nobody"] != 1 {
		t.Errorf("an answered-empty search was repeated: %d", empty.searches["nobody"])
	}
}

func TestShowCache_ACancelledLookupIsNotCached(t *testing.T) {
	source := newScripted()
	source.gates["pod"] = make(chan struct{})
	cache := &book.ShowCache{Source: source}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { cache.For(ctx, "pod"); close(done) }()
	time.Sleep(20 * time.Millisecond)
	cancel()
	<-done
	close(source.gates["pod"])
	cache.For(t.Context(), "pod")
	if source.searches["pod"] != 2 {
		t.Errorf("searches %d, want the cancelled one and a fresh one", source.searches["pod"])
	}
}

// A show's feed gains an episode a week: what the cache knows of it is read again after a day, without another search,
// and a feed that is down then leaves what it said before.
func TestShowCache_AKnownShowsFeedIsReadAgainAfterADay(t *testing.T) {
	source := newScripted()
	now := time.Unix(1_700_000_000, 0)
	cache := &book.ShowCache{Source: source, Now: func() time.Time { return now }}
	numbered := func(title string) string {
		return book.EpisodeOfFile(book.EpisodeInfo{Show: "pod", Title: title, TitleUnique: true}, cache.For(t.Context(), "pod")).GUID
	}
	if got := numbered("One"); got != "g" {
		t.Fatalf("the feed's first episode = %q", got)
	}
	source.episodes = []podcast.Episode{{GUID: "g2", Title: "Two", Date: "2024-01-08"}}
	if got := numbered("Two"); got != "" || source.feeds != 1 {
		t.Fatalf("the feed was read %d times within the day, guid %q", source.feeds, got)
	}
	now = now.Add(25 * time.Hour)
	if got := numbered("Two"); got != "g2" || source.feeds != 2 || source.searches["pod"] != 1 {
		t.Errorf("after a day: guid %q, %d feed reads, %d searches; want the new episode, 2 and 1", got, source.feeds, source.searches["pod"])
	}
	now = now.Add(25 * time.Hour)
	source.feedErrs = 1
	if got := numbered("Two"); got != "g2" || source.feeds != 3 {
		t.Errorf("while the feed is down: guid %q after %d reads, want what it said before", got, source.feeds)
	}
}
