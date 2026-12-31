package tv

import (
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/identify/parsetv"
)

func TestNumberingRuleMovesTheGroupsNumbers(t *testing.T) {
	now := time.Date(2020, 3, 1, 0, 0, 0, 0, time.UTC)
	refs := func(name string, season, episode int, next string) []string {
		rule, ok := NumberingRule(name, season, episode, now)
		if !ok {
			return nil
		}
		info, _ := parsetv.ParsePath(next, now)
		var out []string
		for _, key := range renumbered(info, rule, now) {
			out = append(out, key.MediaRef)
		}
		return out
	}
	if got := refs("Harbor.Lights.S01E13.1080p-GRP.mkv", 2, 1, "Harbor.Lights.S01E15.1080p-GRP.mkv"); len(got) != 1 || got[0] != MediaRef(2, 3) {
		t.Errorf("moved = %v", got)
	}
	if got := refs("Harbor.Lights.S01E13.1080p-GRP.mkv", 2, 1, "Harbor.Lights.S03E15.1080p-GRP.mkv"); got != nil {
		t.Errorf("another season moved: %v", got)
	}
	if got := refs("Harbor.Lights.S01E13.1080p-GRP.mkv", 2, 1, "Harbor.Lights.S01E02.1080p-GRP.mkv"); got != nil {
		t.Errorf("a number before the first episode: %v", got)
	}
	if _, ok := NumberingRule("Harbor.Lights.S01E03.1080p-GRP.mkv", 1, 3, now); ok {
		t.Error("placing a file where its name says teaches nothing")
	}
}
