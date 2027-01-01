package app

import (
	"fmt"
	"io"
	"log/slog"
	"testing"

	"github.com/makearr/Solarr/cmd/solarr/adapters/adaptertest"
	"github.com/makearr/Solarr/cmd/solarr/adapters/storage"
	"github.com/makearr/Solarr/cmd/solarr/adapters/workcatalog"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/screen"
	"github.com/makearr/Solarr/internal/media/tv"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// The library check answers for a whole library, so each of its categories records only what lies in it: the
// figures are summed over categories, and a suggestion counts once.
func TestRuleFiguresJob_CountsASuggestionOnceForALibraryOfSeveralCategories(t *testing.T) {
	cache := adaptertest.NewSettings(t)
	opened := adaptertest.NewLibrary(t)
	people := library.NewPeople(opened)
	if err := people.SeedGenreTree(t.Context(), screen.GenreTree.Key, 1, []library.GenreTreeTag{{Name: "Animation"}}); err != nil {
		t.Fatal(err)
	}
	registry, err := media.NewRegistry(tv.Module{})
	if err != nil {
		t.Fatal(err)
	}
	series, _ := cache.CreateCategory(t.Context(), "tv", "Series", 10)
	section, err := cache.AddLibraryType(t.Context(), series.ID, "tv", "documentary")
	if err != nil {
		t.Fatal(err)
	}
	anime, _ := cache.CreateCategory(t.Context(), "tv", "Anime", 10)
	if _, err := cache.SetCategoryKind(t.Context(), anime.ID, "anime"); err != nil {
		t.Fatal(err)
	}
	now := clock.NewFakeAtEpoch().Now()
	// One cartoon wanted in the library itself, one in both of its categories: two works belong elsewhere.
	for title, categories := range map[string][]int64{"Cartoon": {section.ID}, "Doodle": {series.ID, section.ID}} {
		result, err := library.NewSeries(opened).Upsert(t.Context(), now, library.SeriesWrite{
			Work: library.WorkIdentity{MediaType: "tv", CanonicalTitle: title, SortTitle: title}, OriginalLanguage: "ja",
			IDs: []library.ExternalIDWrite{{Provider: "tvdb", ExternalID: title}}, Genres: []string{"Animation"}, GenreSource: "tmdb", GenreTree: "screen",
		})
		if err != nil {
			t.Fatal(err)
		}
		for i, category := range categories {
			request := library.SeasonRequest{WorkID: result.WorkID, MediaRef: fmt.Sprintf("s%02d", i+1), CategoryID: category, ProfileID: 1}
			if _, err := library.NewDesired(opened).EnsureSeasonItem(t.Context(), request); err != nil {
				t.Fatal(err)
			}
		}
	}
	job := ruleFiguresJob{
		counters: library.NewCategoryCounters(opened, clock.NewFakeAtEpoch()), cache: cache, logger: slog.New(slog.NewTextHandler(io.Discard, nil)), clock: clock.NewFakeAtEpoch(),
		duplicates: storage.Duplicates{Store: library.NewDuplicates(opened), Settings: cache, ByName: workcatalog.MediaTypes{Registry: registry}.DuplicatesByName, Registry: registry},
		suggester:  workcatalog.Suggester{Registry: registry, Settings: cache, People: people, Works: library.NewWorks(opened)},
		checks:     workcatalog.CheckStore{Results: library.NewCheckResults(opened), Works: library.NewWorks(opened), Settings: cache},
	}
	if err := job.Run(t.Context(), jobs.Job{}); err != nil {
		t.Fatal(err)
	}
	stored := storage.FilesCounts{Counters: library.NewCounters(opened)}
	count := func(categoryIDs ...int64) int64 {
		t.Helper()
		figures, err := stored.FilesCounts(t.Context(), categoryIDs)
		if err != nil || figures.BelongsElsewhere == nil {
			t.Fatalf("figures of %v = %+v, %v", categoryIDs, figures, err)
		}
		return *figures.BelongsElsewhere
	}
	if whole, own, member := count(series.ID, section.ID), count(series.ID), count(section.ID); whole != 2 || own != 1 || member != 1 {
		t.Errorf("belongs elsewhere: library %d, its first category %d, the further one %d; want 2, 1, 1", whole, own, member)
	}
	check, err := job.suggester.Check(t.Context(), series.ID)
	if err != nil || len(check.Misplaced) != 2 {
		t.Errorf("check lists %+v, %v; want each work once", check.Misplaced, err)
	}
}
