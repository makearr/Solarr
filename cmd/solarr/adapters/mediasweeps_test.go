package adapters_test

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/makearr/Solarr/cmd/solarr/adapters"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/scanning/scan"
	"github.com/makearr/Solarr/migrations"
)

func newSweepCache(t *testing.T) *settings.Cache {
	t.Helper()
	directory := t.TempDir()
	backups := filepath.Join(directory, "backups")
	if err := os.MkdirAll(backups, 0o750); err != nil {
		t.Fatalf("create backup directory: %v", err)
	}
	opened, err := store.Open(t.Context(), clock.NewFakeAtEpoch(), store.Config{
		Name: "settings", Path: filepath.Join(directory, "settings.db"), Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = opened.Close() })
	owner, err := migrations.Settings()
	if err != nil {
		t.Fatalf("load migrations: %v", err)
	}
	if err := store.Migrate(t.Context(), opened, backups, owner); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	cache, err := settings.NewCache(t.Context(), opened)
	if err != nil {
		t.Fatalf("NewCache: %v", err)
	}
	return cache
}

// namedConsumer tells two sweeps apart.
type namedConsumer string

func (n namedConsumer) Observe(_ context.Context, _ settings.RootFolder, _ int64, batch []scan.Observed) error {
	for _, one := range batch {
		observations = append(observations, string(n)+":"+one.File.RelPath)
	}
	return nil
}

// observations is what the consumers were handed, as "consumer:path".
var observations []string

// sweeping is a media type that scans with the consumer it names; an empty name declares no consumer.
type sweeping struct {
	key      media.Key
	consumer namedConsumer
	claim    func(string) scan.Claim
}

func (s sweeping) Descriptor() media.Descriptor { return media.Descriptor{Key: s.key} }

func (s sweeping) ScanSweep() scan.Sweep {
	if s.consumer == "" {
		return scan.Sweep{}
	}
	return scan.Sweep{Consumer: s.consumer, Claim: s.claim}
}

// declared is a media type with a descriptor and nothing else.
type declared struct{ key media.Key }

func (d declared) Descriptor() media.Descriptor { return media.Descriptor{Key: d.key} }

func TestMediaSweeps_AnswersTheSweepOfTheLibrarysOwnMediaType(t *testing.T) {
	cache := newSweepCache(t)
	registry, err := media.NewRegistry(
		sweeping{key: "music", consumer: "music's"}, sweeping{key: "tv", consumer: "tv's"},
		sweeping{key: "movie"}, declared{key: "book"},
	)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	ids := map[string]int64{}
	for _, mediaType := range []string{"music", "tv", "movie", "book", "comic"} {
		category, err := cache.CreateCategory(t.Context(), mediaType, mediaType, 10)
		if err != nil {
			t.Fatalf("CreateCategory %s: %v", mediaType, err)
		}
		ids[mediaType] = category.ID
	}
	sweeps := adapters.MediaSweeps{Registry: registry, Cache: cache}

	// Declares the capability but no consumer, has no scanning at all, has no module: no sweep.
	want := map[string]string{"music": "music's", "tv": "tv's", "movie": "", "book": "", "comic": ""}
	for mediaType, expected := range want {
		observations = nil
		sweep, found := sweeps.SweepFor(ids[mediaType])
		if found != (expected != "") {
			t.Errorf("SweepFor(%s library) found = %v", mediaType, found)
			continue
		}
		if !found {
			continue
		}
		if err := sweep.Consumer.Observe(t.Context(), settings.RootFolder{ID: 1}, ids[mediaType], []scan.Observed{{File: scan.Found{RelPath: "a.mkv"}}}); err != nil {
			t.Fatalf("Observe: %v", err)
		}
		if !slices.Equal(observations, []string{expected + ":a.mkv"}) {
			t.Errorf("SweepFor(%s library) handed the file to %v, want %s", mediaType, observations, expected)
		}
	}
	if _, found := sweeps.SweepFor(9999); found {
		t.Error("SweepFor answered a sweep for a category that does not exist")
	}
}

func TestMediaSweeps_ARootSharedByTheTypesOfOneLibraryGivesEachFileToTheTypeThatClaimsIt(t *testing.T) {
	cache := newSweepCache(t)
	episodes := func(rel string) scan.Claim {
		if strings.Contains(rel, "S01E") {
			return scan.ClaimStrong
		}
		return scan.ClaimNone
	}
	registry, err := media.NewRegistry(
		sweeping{key: "tv", consumer: "tv's", claim: episodes},
		sweeping{key: "movie", consumer: "movie's", claim: func(string) scan.Claim { return scan.ClaimWeak }},
	)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	series, err := cache.CreateCategory(t.Context(), "tv", "Anime", 10)
	if err != nil {
		t.Fatalf("CreateCategory: %v", err)
	}
	films, err := cache.AddLibraryType(t.Context(), series.ID, "movie", "")
	if err != nil {
		t.Fatalf("AddLibraryType: %v", err)
	}
	root, err := cache.CreateRootFolder(t.Context(), "/media/anime", "")
	if err != nil {
		t.Fatalf("CreateRootFolder: %v", err)
	}
	for _, category := range []int64{series.ID, films.ID} {
		if err := cache.AttachRootFolder(t.Context(), settings.CategoryRoot{CategoryID: category, RootFolderID: root.ID, Weight: 1}); err != nil {
			t.Fatalf("AttachRootFolder: %v", err)
		}
	}
	sweep, _ := adapters.MediaSweeps{Registry: registry, Cache: cache}.SweepFor(series.ID)
	observations = nil
	batch := []scan.Observed{{File: scan.Found{RelPath: "Show/S01E01.mkv"}}, {File: scan.Found{RelPath: "Film (2019)/Film.mkv"}}}
	if err := sweep.Consumer.Observe(t.Context(), settings.RootFolder{ID: root.ID}, series.ID, batch); err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if want := []string{"tv's:Show/S01E01.mkv", "movie's:Film (2019)/Film.mkv"}; !slices.Equal(observations, want) {
		t.Errorf("observations = %v, want %v", observations, want)
	}
}

type claimsNamed struct{}

func (claimsNamed) ScreenFiles(_ context.Context, _ int64, _ settings.RootFolder, batch []scan.Observed) []string {
	reasons := make([]string, len(batch))
	for i, one := range batch {
		if strings.Contains(one.File.RelPath, "claimed") {
			reasons[i] = "it says so"
		}
	}
	return reasons
}

type recordingHold struct{ held []string }

func (h *recordingHold) Hold(_ context.Context, _ settings.RootFolder, files []scan.Observed, reasons []string) error {
	for i, one := range files {
		h.held = append(h.held, one.File.RelPath+"|"+reasons[i])
	}
	return nil
}

func TestMediaSweeps_AFileTheScreeningTypeClaimsIsHeldAndNeverReachesTheTypeOfThatRoot(t *testing.T) {
	cache := newSweepCache(t)
	registry, err := media.NewRegistry(sweeping{key: "movie", consumer: "movie's"}, sweeping{key: "adult", consumer: "adult's"})
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	films, err := cache.CreateCategory(t.Context(), "movie", "Films", 10)
	if err != nil {
		t.Fatalf("CreateCategory: %v", err)
	}
	hold := &recordingHold{}
	sweeps := adapters.MediaSweeps{Registry: registry, Cache: cache, Screener: claimsNamed{}, ScreenType: "adult", Hold: hold}
	batch := []scan.Observed{{File: scan.Found{RelPath: "a/claimed.mkv"}}, {File: scan.Found{RelPath: "b/plain.mkv"}}}
	observe := func() {
		observations, hold.held = nil, nil
		sweep, _ := sweeps.SweepFor(films.ID)
		if err := sweep.Consumer.Observe(t.Context(), settings.RootFolder{ID: 1}, films.ID, batch); err != nil {
			t.Fatalf("Observe: %v", err)
		}
	}
	observe()
	if !slices.Equal(observations, []string{"movie's:a/claimed.mkv", "movie's:b/plain.mkv"}) || len(hold.held) != 0 {
		t.Errorf("without an adult library: observed %v, held %v; want both files to the type", observations, hold.held)
	}
	if _, err := cache.CreateCategory(t.Context(), "adult", "Scenes", 20); err != nil {
		t.Fatalf("CreateCategory: %v", err)
	}
	observe()
	if !slices.Equal(observations, []string{"movie's:b/plain.mkv"}) || !slices.Equal(hold.held, []string{"a/claimed.mkv|it says so"}) {
		t.Errorf("with an adult library: observed %v, held %v; want the claimed file held and the other observed", observations, hold.held)
	}
}
