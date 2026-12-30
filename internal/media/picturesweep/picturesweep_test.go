package picturesweep_test

import (
	"context"
	"fmt"
	"reflect"
	"sync"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media/picturesweep"
)

type fakeReader struct {
	set         library.PictureSet
	suggestions []string
}

func (f fakeReader) PictureAddressesOf(context.Context, string, string, int) (library.PictureSet, error) {
	return f.set, nil
}

func (f fakeReader) SuggestionPicturesOf(context.Context, string, int) ([]string, error) {
	return f.suggestions, nil
}

type fakeCache struct {
	mu      sync.Mutex
	stored  map[string]bool
	cached  map[string]bool
	adopted []string
	ensured []string
}

func (f *fakeCache) Stored(address string) bool { return f.stored[address] }
func (f *fakeCache) Cached(address string) bool { return f.cached[address] }

func (f *fakeCache) Adopt(_ context.Context, address string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.adopted = append(f.adopted, address)
	return "key", nil
}

func (f *fakeCache) Ensure(_ context.Context, address string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensured = append(f.ensured, address)
	return "key", nil
}

func TestJob_KeepsLibraryPicturesAndLetsSuggestionsGoToTheEvictableCacheOnly(t *testing.T) {
	reader := fakeReader{
		set:         library.PictureSet{Posters: []string{"poster-a", "poster-kept"}, Logos: []string{"logo"}, Photos: []string{"photo-a", "photo-b"}},
		suggestions: []string{"suggestion-new", "suggestion-cached", "suggestion-kept"},
	}
	cache := &fakeCache{stored: map[string]bool{"poster-kept": true, "suggestion-kept": true}, cached: map[string]bool{"suggestion-cached": true}}
	if err := picturesweep.New(picturesweep.Config{MediaType: "tv", OrganisationKind: "network", Reader: reader, Cache: cache}).Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatal(err)
	}
	if got := sorted(cache.adopted); !reflect.DeepEqual(got, []string{"logo", "photo-a", "photo-b", "poster-a"}) {
		t.Errorf("adopted = %v, want the library's missing pictures, every credited person's photo included", got)
	}
	if !reflect.DeepEqual(cache.ensured, []string{"suggestion-new"}) {
		t.Errorf("ensured = %v, want only the suggestion neither kept nor cached", cache.ensured)
	}
}

func TestJob_FetchesAtMostOneBatchAPassAndLeavesTheRestForTheNext(t *testing.T) {
	var photos []string
	for i := range 1600 {
		photos = append(photos, fmt.Sprintf("photo-%d", i))
	}
	cache := &fakeCache{stored: map[string]bool{}, cached: map[string]bool{}}
	job := picturesweep.New(picturesweep.Config{MediaType: "tv", Reader: fakeReader{set: library.PictureSet{Photos: photos}}, Cache: cache})
	if err := job.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatal(err)
	}
	if len(cache.adopted) != 1500 {
		t.Fatalf("first pass fetched %d, want one batch of 1500", len(cache.adopted))
	}
	for _, address := range cache.adopted {
		cache.stored[address] = true
	}
	cache.adopted = nil
	if err := job.Run(t.Context(), jobs.Job{}); err != nil || len(cache.adopted) != 100 {
		t.Errorf("second pass fetched %d, %v; want the 100 left, resuming where the first stopped", len(cache.adopted), err)
	}
}

type followingCache struct {
	*fakeCache
	wanted, missing, again int
}

func (f *followingCache) Progress(_ context.Context, _ string, wanted, missing int) {
	f.wanted, f.missing = wanted, missing
}

func (f *followingCache) Again(context.Context, string) { f.again++ }

// A sweep with pictures left over asks to run again and says how many it still lacks.
func TestJob_AsksToRunAgainWhileMoreAreLeft(t *testing.T) {
	var photos []string
	for i := range 1600 {
		photos = append(photos, fmt.Sprintf("photo-%d", i))
	}
	cache := &followingCache{fakeCache: &fakeCache{stored: map[string]bool{}, cached: map[string]bool{}}}
	job := picturesweep.New(picturesweep.Config{MediaType: "tv", Reader: fakeReader{set: library.PictureSet{Photos: photos}}, Cache: cache})
	if err := job.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatal(err)
	}
	if cache.wanted != 1600 || cache.missing != 100 || cache.again != 1 {
		t.Fatalf("wanted %d missing %d again %d, want 1600, 100, 1", cache.wanted, cache.missing, cache.again)
	}
	for _, address := range cache.adopted {
		cache.stored[address] = true
	}
	if err := job.Run(t.Context(), jobs.Job{}); err != nil || cache.missing != 0 || cache.again != 1 {
		t.Errorf("last chunk: missing %d again %d, %v; want 0 and no further run", cache.missing, cache.again, err)
	}
}

func sorted(values []string) []string {
	out := append([]string(nil), values...)
	for i := range out {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

// patientCache is a cache whose adoption of "broken" fails and which keeps the failures the sweep reports.
type patientCache struct {
	fakeCache
	waiting map[string]bool
	failed  []string
	fetched []string
}

func (p *patientCache) Adopt(ctx context.Context, address string) (string, error) {
	if address == "broken" {
		return "", fmt.Errorf("provider answered 404")
	}
	return p.fakeCache.Adopt(ctx, address)
}

func (p *patientCache) Waiting(context.Context, string) (func(string) bool, error) {
	return func(address string) bool { return p.waiting[address] }, nil
}

func (p *patientCache) Failed(_ context.Context, scope string, addresses []string) error {
	p.failed = append(p.failed, scope+":"+fmt.Sprint(addresses))
	return nil
}

func (p *patientCache) Fetched(_ context.Context, _ string, addresses []string) error {
	p.fetched = append(p.fetched, addresses...)
	return nil
}

func TestJob_ReportsWhatFailedAndSkipsWhatWaitsToBeTriedAgain(t *testing.T) {
	cache := &patientCache{
		fakeCache: fakeCache{stored: map[string]bool{}, cached: map[string]bool{}},
		waiting:   map[string]bool{"poster-waiting": true},
	}
	reader := fakeReader{set: library.PictureSet{Posters: []string{"poster-waiting", "broken", "poster-ok"}}}
	if err := picturesweep.New(picturesweep.Config{MediaType: "movie", Reader: reader, Cache: cache}).Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatal(err)
	}
	if got := sorted(cache.adopted); !reflect.DeepEqual(got, []string{"poster-ok"}) {
		t.Errorf("adopted = %v, want only the picture that is neither waiting nor broken", got)
	}
	if !reflect.DeepEqual(cache.failed, []string{"movie.artwork:[broken]"}) || !reflect.DeepEqual(cache.fetched, []string{"poster-ok"}) {
		t.Errorf("failed = %v, fetched = %v, want the broken one reported failed and the good one fetched", cache.failed, cache.fetched)
	}
}
