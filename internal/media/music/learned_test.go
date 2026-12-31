package music_test

import (
	"context"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/identify/learned"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/platform/clock"
)

type corrections []learned.Rule

func (c corrections) Lookup(context.Context, int64, []string) ([]learned.Rule, error) { return c, nil }
func (corrections) Applied(context.Context, time.Time, []int64) error                 { return nil }

func TestMatchUnits_LibraryScanAsksTheLearnedRules(t *testing.T) {
	request := batch.MatchRequest{CategoryID: 1, SourcePath: "/music", InPlace: true, Units: []inspect.Unit{{Media: []inspect.File{
		{RelPath: "Some Band/Live/01.flac"}, {RelPath: "Some Band/Live/02.flac"},
	}}}}
	rule := learned.Rule{ID: 1, Kind: learned.KindName, Key: "some band live", Provider: music.ProviderReleaseGroup, ExternalID: "g"}
	match := func(rules ...learned.Rule) batch.UnitMatch {
		recall := batch.Recall{Rules: corrections(rules), Clock: clock.NewFake(time.Unix(0, 0))}
		return music.NewMatcher(music.MatcherConfig{Recall: recall}).MatchUnits(context.Background(), request)[0]
	}
	placed := match(rule)
	if placed.External == nil || placed.External.ExternalID != "g" || placed.Files["Some Band/Live/02.flac"].Work == nil {
		t.Fatalf("placed = %+v", placed)
	}
	rule.Key = "another band live"
	if other := match(rule); other.External != nil {
		t.Errorf("a rule of other names placed the unit: %+v", other.External)
	}
}
