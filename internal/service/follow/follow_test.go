package follow_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/storetest"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/service/follow"
	"github.com/makearr/Solarr/migrations"
)

// fakeType is a media type whose follows find a fixed list and record what they add and search.
type fakeType struct {
	key        media.Key
	candidates []media.FollowCandidate
	limit      int
	added      *[]string
	searched   *[]int64
	seen       *[]media.Follow
	onAdd      func()
	// older are found only by a follow with no catalogue start.
	older []media.FollowCandidate
}

func (f fakeType) Descriptor() media.Descriptor {
	return media.Descriptor{Key: f.key, FollowSubjects: []string{"person"}, FollowOptions: []media.FollowOption{
		{Key: "monitor", Choices: []media.Choice{{Key: "all"}, {Key: "future"}}},
		{Key: "kinds", Many: true, Choices: []media.Choice{{Key: "a"}, {Key: "b"}}},
	}}
}

func (f fakeType) FollowCandidates(_ context.Context, followed media.Follow) ([]media.FollowCandidate, error) {
	*f.seen = append(*f.seen, followed)
	if followed.CatalogueSince == 0 {
		return append(slices.Clone(f.candidates), f.older...), nil
	}
	return f.candidates, nil
}

func (f fakeType) AddFollowed(_ context.Context, _ media.Follow, candidate media.FollowCandidate) error {
	*f.added = append(*f.added, candidate.ExternalID)
	f.onAdd()
	return nil
}

func (f fakeType) FollowLimit(media.Follow) int { return f.limit }

func (f fakeType) SearchFollowed(_ context.Context, followed media.Follow) error {
	*f.searched = append(*f.searched, followed.SubjectID)
	return nil
}

// plainType declares a media type with nothing to follow.
type plainType struct{}

func (plainType) Descriptor() media.Descriptor { return media.Descriptor{Key: "plain"} }

type libraries map[int64]settings.Category

func (l libraries) Category(id int64) (settings.Category, bool) {
	category, ok := l[id]
	return category, ok
}

func openLibrary(t *testing.T) *store.Store {
	t.Helper()
	directory := t.TempDir()
	if err := os.MkdirAll(filepath.Join(directory, "backups"), 0o755); err != nil {
		t.Fatal(err)
	}
	opened, err := storetest.Open(t, clock.NewFakeAtEpoch(), store.Config{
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
	if err := store.Migrate(t.Context(), opened, filepath.Join(directory, "backups"), owner); err != nil {
		t.Fatal(err)
	}
	return opened
}

type fixture struct {
	service  follow.Service
	added    []string
	searched []int64
	seen     []media.Follow
	subject  library.Subject
	// onAdd runs after each addition.
	onAdd func()
	// candidates are the module's own list, for a test to change in place.
	candidates []media.FollowCandidate
}

func newFixture(t *testing.T, older ...media.FollowCandidate) *fixture {
	t.Helper()
	opened := openLibrary(t)
	f := &fixture{}
	module := fakeType{
		key: "fake", limit: 2, older: older, added: &f.added, searched: &f.searched, seen: &f.seen,
		onAdd: func() {
			if f.onAdd != nil {
				f.onAdd()
			}
		},
		candidates: []media.FollowCandidate{
			{Provider: "p", ExternalID: "held", Held: true},
			{Provider: "p", ExternalID: "excluded"},
			{Provider: "p", ExternalID: "c"}, {Provider: "p", ExternalID: "d"}, {Provider: "p", ExternalID: "e"},
		},
	}
	f.candidates = module.candidates
	registry, err := media.NewRegistry(module, plainType{})
	if err != nil {
		t.Fatal(err)
	}
	if err := library.NewExclusions(opened).Exclude(t.Context(), time.Unix(1, 0), "fake", "Gone",
		[]library.ExternalIDWrite{{Provider: "p", ExternalID: "excluded"}}); err != nil {
		t.Fatal(err)
	}
	f.subject = library.Subject{Type: "person", ID: 42}
	f.service = follow.Service{
		Subscriptions: library.NewSubscriptions(opened), Exclusions: library.NewExclusions(opened), Media: registry,
		Libraries: libraries{1: {ID: 1, MediaType: "fake"}, 2: {ID: 2, MediaType: "plain"}},
		Clock:     clock.NewFakeAtEpoch(), Logger: slog.New(slog.DiscardHandler),
	}
	return f
}

func TestPreview_SaysWhatTheNextRunAddsAndWhatItSkips(t *testing.T) {
	f := newFixture(t)
	preview, err := f.service.Preview(t.Context(), f.subject, 0, follow.Request{CategoryID: 1, Options: map[string][]string{"monitor": {"all"}}})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, candidate := range preview.WouldAdd {
		ids = append(ids, candidate.ExternalID)
	}
	if !slices.Equal(ids, []string{"c", "d"}) || preview.More != 1 || preview.Held != 2 || preview.Limit != 2 {
		t.Errorf("preview = %v, more %d, held %d, limit %d; want c and d, 1 more, 2 held, limit 2", ids, preview.More, preview.Held, preview.Limit)
	}
	if len(f.added) != 0 {
		t.Errorf("a preview added %v", f.added)
	}
	if got := f.seen[0].FiltersJSON; got != `{"monitor":"all"}` {
		t.Errorf("the module saw options %s, want the one choice stored as a value", got)
	}
}

func TestFollow_RunAddsUpToTheLimitAndSearchesWhenAsked(t *testing.T) {
	f := newFixture(t)
	followed, err := f.service.Follow(t.Context(), f.subject, 7, follow.Request{
		CategoryID: 1, Roles: []string{"actor"}, Options: map[string][]string{"kinds": {"a", "b"}}, Search: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if followed.CategoryID != 1 || !slices.Equal(followed.MediaTypes, []string{"fake"}) || followed.FiltersJSON != `{"kinds":["a","b"]}` {
		t.Errorf("follow = %+v; want it in library 1, for the library's type, with the options", followed)
	}
	payload, _ := json.Marshal(follow.Payload{SubscriptionID: followed.ID, Search: true})
	if err := f.service.Run(t.Context(), jobs.Job{Payload: payload}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.added, []string{"c", "d"}) || !slices.Equal(f.searched, []int64{42}) {
		t.Errorf("added %v, searched %v; want c and d, then a search for the person", f.added, f.searched)
	}
}

func TestFollow_RefusesWhatTheLibraryCannotTake(t *testing.T) {
	f := newFixture(t)
	for _, tc := range []struct {
		request follow.Request
		want    error
	}{
		{follow.Request{CategoryID: 9}, follow.ErrNoLibrary},
		{follow.Request{CategoryID: 2}, follow.ErrNotFollowable},
		{follow.Request{CategoryID: 1, Options: map[string][]string{"monitor": {"sometimes"}}}, follow.ErrInvalidOption},
	} {
		if _, err := f.service.Follow(t.Context(), f.subject, 7, tc.request); !errors.Is(err, tc.want) {
			t.Errorf("%+v: err = %v, want %v", tc.request, err, tc.want)
		}
	}
}

// SYNC-6: a follow with no library, or whose library is gone, expands nothing rather than landing in the first library.
func TestFollow_RunSkipsAFollowWithoutALibrary(t *testing.T) {
	f := newFixture(t)
	if _, err := f.service.Subscriptions.Follow(t.Context(), time.Unix(1, 0), f.subject, 7, library.FollowRequest{CategoryID: 99, MediaType: "fake"}); err != nil {
		t.Skipf("fixture cannot hold a follow of an unknown library: %v", err)
	}
	if err := f.service.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatal(err)
	}
	if len(f.added) != 0 {
		t.Errorf("a follow without a library added %v", f.added)
	}
}

// A stored follow whose first run could not be queued is not a plain success: the caller is told, the follow stays.
func TestFollow_ARunThatCannotBeQueuedIsReportedAndTheFollowStays(t *testing.T) {
	f := newFixture(t)
	opened := openLibrary(t)
	f.service.Queue = jobs.NewQueue(opened, clock.NewFakeAtEpoch(), jobs.NewRegistry(), jobs.NoJitter)
	followed, err := f.service.Follow(t.Context(), f.subject, 7, follow.Request{CategoryID: 1, Search: true})
	if !errors.Is(err, follow.ErrRunNotQueued) {
		t.Fatalf("err = %v, want ErrRunNotQueued", err)
	}
	if follows, err := f.service.Follows(t.Context(), f.subject, 7); err != nil || len(follows) != 1 || follows[0].ID != followed.ID {
		t.Errorf("follows = %+v, %v; want the stored follow", follows, err)
	}
}

// A sweep reads at most its budget of follows, the longest unread first, so the rest are read by the next sweeps.
func TestFollow_SweepReadsOnlyItsBudgetOldestReadFirst(t *testing.T) {
	f := newFixture(t)
	f.service.SweepBudget = func() int { return 2 }
	for _, id := range []int64{1, 2, 3} {
		if _, err := f.service.Follow(t.Context(), library.Subject{Type: "person", ID: id}, 7, follow.Request{CategoryID: 1}); err != nil {
			t.Fatal(err)
		}
	}
	readSubjects := func() []int64 {
		var ids []int64
		for _, seen := range f.seen {
			ids = append(ids, seen.SubjectID)
		}
		return ids
	}
	f.seen = nil
	for sweep, want := range [][]int64{{1, 2}, {3, 1}, {2, 1}} {
		f.seen = nil
		if err := f.service.Run(t.Context(), jobs.Job{}); err != nil {
			t.Fatal(err)
		}
		if got := readSubjects(); !slices.Equal(got, want) {
			t.Errorf("sweep %d read %v, want %v", sweep+1, got, want)
		}
		f.service.Clock.(*clock.Fake).Advance(time.Minute)
	}
}

func TestFollow_AStoppedRunAddsNothingMore(t *testing.T) {
	f := newFixture(t)
	followed, err := f.service.Follow(t.Context(), f.subject, 7, follow.Request{CategoryID: 1, Roles: []string{"actor"}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	f.onAdd = stop
	payload, _ := json.Marshal(follow.Payload{SubscriptionID: followed.ID})
	_ = f.service.Run(ctx, jobs.Job{Payload: payload})
	if !slices.Equal(f.added, []string{"c"}) {
		t.Errorf("added %v, want only the one before the stop", f.added)
	}
}

func TestPreview_OfAFollowThatExistsTakesWhatThatFollowTakes(t *testing.T) {
	f := newFixture(t)
	f.service.CatalogueSince = func(context.Context, int64) (int64, error) { return 1234, nil }
	request := follow.Request{CategoryID: 1}
	preview := func(userID int64) media.Follow {
		t.Helper()
		asked := len(f.seen)
		if _, err := f.service.Preview(t.Context(), f.subject, userID, request); err != nil {
			t.Fatal(err)
		}
		return f.seen[asked]
	}

	if seen := preview(0); seen.CatalogueSince != 0 || !seen.Preview {
		t.Errorf("before following: since %d, preview %v", seen.CatalogueSince, seen.Preview)
	}
	if _, err := f.service.Follow(t.Context(), f.subject, 0, request); err != nil && !errors.Is(err, follow.ErrRunNotQueued) {
		t.Fatal(err)
	}
	if seen := preview(0); seen.CatalogueSince != 1234 || !seen.Preview {
		t.Errorf("an existing follow: since %d, preview %v", seen.CatalogueSince, seen.Preview)
	}
}

// A follow made before catalogue releases were listed says how many older ones it leaves out, and taking them forgets
// its start.
func TestFollow_OlderCatalogueReleasesAreCountedAndTaken(t *testing.T) {
	f := newFixture(t, media.FollowCandidate{Provider: "p", ExternalID: "old"}, media.FollowCandidate{Provider: "p", ExternalID: "old-held", Held: true})
	since := int64(1234)
	f.service.CatalogueSince = func(context.Context, int64) (int64, error) { return since, nil }
	var forgotten []int64
	f.service.TakeOlder = func(_ context.Context, id int64) error {
		forgotten, since = append(forgotten, id), 0
		return nil
	}
	request := follow.Request{CategoryID: 1}
	followed, err := f.service.Follow(t.Context(), f.subject, 0, request)
	if err != nil && !errors.Is(err, follow.ErrRunNotQueued) {
		t.Fatal(err)
	}
	if preview, err := f.service.Preview(t.Context(), f.subject, 0, request); err != nil || preview.Older != 1 || len(forgotten) != 0 {
		t.Fatalf("older = %d, %v, forgotten %v; want 1 and nothing forgotten", preview.Older, err, forgotten)
	}
	request.TakeOlder = true
	if _, err := f.service.Follow(t.Context(), f.subject, 0, request); err != nil && !errors.Is(err, follow.ErrRunNotQueued) {
		t.Fatal(err)
	}
	if preview, err := f.service.Preview(t.Context(), f.subject, 0, request); err != nil || preview.Older != 0 || !reflect.DeepEqual(forgotten, []int64{followed.ID}) {
		t.Errorf("older = %d, %v, forgotten %v; want 0 after taking them", preview.Older, err, forgotten)
	}
}

func TestFollow_ALibraryOfOneKindTakesItsKindAndOnlyWhatItsTypeOffersIsFollowed(t *testing.T) {
	f := newFixture(t)
	var asked []string
	f.service.Admits = func(_ context.Context, _ settings.Category, traits media.Traits) (bool, error) {
		asked = append(asked, traits.OriginalLanguage)
		return traits.OriginalLanguage == "ja", nil
	}
	// Of the fixture's three unheld candidates: one of the library's kind, one of another and one unjudged.
	f.candidates[2].Traits = &media.Traits{OriginalLanguage: "ja"}
	f.candidates[3].Traits = &media.Traits{OriginalLanguage: "en"}
	preview, err := f.service.Preview(t.Context(), f.subject, 0, follow.Request{CategoryID: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(preview.WouldAdd) != 2 || preview.OtherKind != 1 {
		t.Errorf("preview would add %d, other kind %d; want 2 and 1", len(preview.WouldAdd), preview.OtherKind)
	}
	if _, err := f.service.Follow(t.Context(), f.subject, 7, follow.Request{CategoryID: 1}); err != nil {
		t.Fatal(err)
	}
	if err := f.service.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"c", "e"}; !reflect.DeepEqual(f.added, want) {
		t.Errorf("added %v, want %v", f.added, want)
	}
	organisation := library.Subject{Type: "organisation", ID: 9}
	if _, err := f.service.Follow(t.Context(), organisation, 7, follow.Request{CategoryID: 1}); !errors.Is(err, follow.ErrNotFollowable) {
		t.Errorf("following what the type does not offer = %v, want ErrNotFollowable", err)
	}
	if _, err := f.service.Preview(t.Context(), organisation, 7, follow.Request{CategoryID: 1}); !errors.Is(err, follow.ErrNotFollowable) {
		t.Errorf("previewing what the type does not offer = %v, want ErrNotFollowable", err)
	}
}
