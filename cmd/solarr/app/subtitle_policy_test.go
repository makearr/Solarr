package app

import (
	"testing"

	"github.com/makearr/Solarr/internal/identify/subtitlefile"
)

func TestSubtitleRulesOf_ReadsEachForcedSetting(t *testing.T) {
	for stored, want := range map[string]subtitlefile.Policy{
		"keep":        {HearingImpaired: subtitlefile.Prefer},
		"keep_search": {SearchForced: true, HearingImpaired: subtitlefile.Prefer},
		"drop":        {DropForced: true, HearingImpaired: subtitlefile.Prefer},
	} {
		if got := subtitleRulesOf(stored, "prefer"); got != want {
			t.Errorf("%s = %+v, want %+v", stored, got, want)
		}
	}
}
