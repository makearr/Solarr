package tv

import (
	"reflect"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/acquiring/indexer"
	"github.com/makearr/Solarr/internal/acquiring/judge"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/parsetv"
)

// Series B's season 3 airs episode 2 as series A's season 1 episode 5: a search asks for A's name and numbering too, and a
// release named so is B's episode 2 (T23, search half).
func TestSearchAsksForAndJudgesTheOtherSeriesNumbering(t *testing.T) {
	w := wanted{
		season: 3, missing: map[int]library.SeriesEpisode{2: {Number: 2}}, allCount: 8, title: "Other Show",
		names: parsetv.CleanTitleSet("Other Show", nil), scene: newSceneNumbers(nil),
		broadcasts: []broadcastNumbering{{title: "Example Show", names: parsetv.CleanTitleSet("Example Show", nil), numbers: map[Key]int{{1, 5}: 2, {1, 6}: 3}}},
	}
	if got, want := w.broadcastQueries(), []judge.Query{{Function: "search", Text: "Example Show S01E05"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("broadcast queries = %+v, want %+v", got, want)
	}
	tiers := w.queries()
	if last := tiers[len(tiers)-1]; len(last) != 1 || last[0].Text != "Example Show S01E05" {
		t.Errorf("last tier = %+v, want the other series' name and numbering", last)
	}
	release, ok := seasonSpec{}.Read(w, indexer.RawItem{Title: "Example.Show.S01E05.1080p.WEB-DL.DDP5.1.H.264-GRP", SizeBytes: 2e9}, judge.Conn{Impl: "newznab"}, addNowForTest)
	if !ok || !reflect.DeepEqual(release.Parts, []int{2}) {
		t.Errorf("release = %+v, %v; want B's episode 2", release.Parts, ok)
	}
	if _, ok := (seasonSpec{}).Read(w, indexer.RawItem{Title: "Example.Show.S01E07.1080p.WEB-DL.DDP5.1.H.264-GRP"}, judge.Conn{Impl: "newznab"}, addNowForTest); ok {
		t.Error("an episode of the other series that is not linked was offered")
	}
}

var addNowForTest = time.Date(2026, 10, 2, 12, 0, 0, 0, time.UTC)
