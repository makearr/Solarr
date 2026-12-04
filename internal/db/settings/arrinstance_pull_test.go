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
