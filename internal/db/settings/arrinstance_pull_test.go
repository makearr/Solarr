package settings_test

import (
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/settings"
)

func TestArrInstancePullIn_ACompanionPullsEverythingUntilAPullIsStored(t *testing.T) {
	fresh := settings.ArrInstance{}
	companion := settings.ArrPull{Present: true, Monitored: true, Unmonitored: true, Automatic: true, Albums: "all"}
	if got := fresh.PullIn(settings.ModeArrCompanion); !reflect.DeepEqual(got, companion) {
		t.Errorf("companion default = %+v, want %+v", got, companion)
	}
	if got := fresh.PullIn(settings.ModeNormal); got.Automatic || got.Unmonitored || got.Present {
		t.Errorf("normal default = %+v, want the manual monitored-only pull", got)
	}
	stored := settings.ArrInstance{SyncJSON: `{"monitored":true,"automatic":false}`}
	if got := stored.PullIn(settings.ModeArrCompanion); got.Automatic || got.Unmonitored {
		t.Errorf("stored pull = %+v, want it kept in companion mode", got)
	}
}

func TestSnapshotLabelOf_ALibraryOfSeveralTypesNamesEachRowByItsType(t *testing.T) {
	cache, _ := newCache(t)
	series, _ := cache.CreateCategory(t.Context(), "tv", "Mixed", 10)
	films, err := cache.AddLibraryType(t.Context(), series.ID, "movie", "")
	if err != nil {
		t.Fatal(err)
	}
	single, _ := cache.CreateCategory(t.Context(), "music", "Songs", 20)
	snapshot := cache.Snapshot()
	for id, want := range map[int64]string{series.ID: "Mixed · Series", films.ID: "Mixed · Movies", single.ID: "Songs"} {
		if got := snapshot.LabelOf(id); got != want {
			t.Errorf("LabelOf(%d) = %q, want %q", id, got, want)
		}
	}
}
