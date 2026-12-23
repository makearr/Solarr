package workcatalog_test

import (
	"context"
	"strings"
	"testing"

	"github.com/makearr/Solarr/cmd/solarr/adapters/adaptertest"
	"github.com/makearr/Solarr/cmd/solarr/adapters/workcatalog"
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
		ScreenPath: func(_ context.Context, rel string) string {
			if strings.Contains(rel, "claimed") {
				return "it says so"
			}
			return ""
		},
		Paths: func(context.Context, int64) (map[int64]string, error) {
			return map[int64]string{1: "a/claimed.mkv", 2: "b/plain.mkv"}, nil
		},
	}
	got, err := suggester.Screened(t.Context(), films)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[1].CategoryID != scenes.ID || got[1].Reason != "it says so" {
		t.Errorf("screened = %+v, want only work 1, for the adult library", got)
	}
	if got, _ := suggester.Screened(t.Context(), scenes); len(got) != 0 {
		t.Errorf("the screening type's own library listed %+v", got)
	}
}
