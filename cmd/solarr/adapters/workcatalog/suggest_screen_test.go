package workcatalog_test

import (
	"context"
	"strings"
	"testing"

	"github.com/makearr/Solarr/cmd/solarr/adapters/adaptertest"
	"github.com/makearr/Solarr/cmd/solarr/adapters/workcatalog"
	"github.com/makearr/Solarr/internal/db/library"
)

func TestSuggesterCheck_AWorkWhoseFileTheScreenClaimsIsListedForTheScreeningLibrary(t *testing.T) {
	cache := adaptertest.NewSettings(t)
	films, err := cache.CreateCategory(t.Context(), "movie", "Films", 10)
	if err != nil {
		t.Fatal(err)
	}
	scenes, err := cache.CreateCategory(t.Context(), "adult", "Scenes", 20)
	if err != nil {
		t.Fatal(err)
	}
	suggester := workcatalog.Suggester{
		Settings: cache, ScreenType: "adult",
		ScreenPath: func(_ context.Context, rel string, identified bool) string {
			if strings.Contains(rel, "claimed") && !identified {
				return "it says so"
			}
			return ""
		},
		Paths: func(context.Context, int64) (map[int64]string, error) {
			return map[int64]string{1: "a/claimed.mkv", 2: "b/plain.mkv", 3: "c/claimed.mkv"}, nil
		},
	}
	works := []library.WorkTraits{{WorkID: 1}, {WorkID: 2}, {WorkID: 3, Matched: true}}
	got, err := suggester.Screened(t.Context(), films, works)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[1].CategoryID != scenes.ID || got[1].Reason != "it says so" {
		t.Errorf("screened = %+v, want only work 1, for the adult library", got)
	}
	if got, _ := suggester.Screened(t.Context(), scenes, works); len(got) != 0 {
		t.Errorf("the screening type's own library listed %+v", got)
	}
}
