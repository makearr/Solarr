package tv

import (
	"testing"

	"github.com/makearr/Solarr/internal/metadata/thexem"
)

func TestANameOfOneSeasonCountsFromThatSeason(t *testing.T) {
	series := Series{Title: "Example Show", Episodes: []Episode{
		{Season: 1, Number: 1}, {Season: 1, Number: 2, Scene: &SceneNumber{Season: 2, Number: 1}}, {Season: 3, Number: 1},
	}}
	numberSeasonNames(&series, []thexem.SeasonName{{Name: "Example Show Sequel", Season: 2}, {Name: "Both", Season: 1}, {Name: "Both", Season: 3}, {Name: "Nowhere", Season: 9}})
	order := entryOrderPrefix + episodeKey("Example Show Sequel")
	if got := series.Episodes[1].Orders; len(got) != 1 || got[order] != (Key{1, 1}) {
		t.Errorf("orders of the scene season's episode = %v, want %s at 1", got, order)
	}
	if series.Episodes[0].Orders != nil || series.Episodes[2].Orders != nil {
		t.Errorf("orders elsewhere = %v, %v, want none", series.Episodes[0].Orders, series.Episodes[2].Orders)
	}
	if len(series.Aliases) != 1 || series.Aliases[0] != "Example Show Sequel" {
		t.Errorf("aliases = %q, want the one season name", series.Aliases)
	}
}
