package comic

import (
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/acquiring/indexer"
	"github.com/makearr/Solarr/internal/acquiring/judge"
)

func TestASeriesWrittenDifferentlyIsReadByTheSecondComparisonOnly(t *testing.T) {
	w := wantedIssues(3)
	raw := indexer.RawItem{Title: "NightHarbor 003 (2019)"}
	w.title, w.names = "Night Harbor 2", map[string]bool{"nightharbor2": true}
	raw.Title = "Night Harbor II 003 (2019)"
	if _, ok := (comicSpec{}).Read(w, raw, judge.Conn{}, time.Time{}); ok {
		t.Fatal("the classic reading takes no other spelling of a number")
	}
	if _, why, ok := (comicSpec{}).ReadFuzzy(w, raw, judge.Conn{}, time.Time{}); !ok || why == "" {
		t.Errorf("ReadFuzzy = %q, %v; want the series read", why, ok)
	}
	raw.Title = "Night Harbor III 003 (2019)"
	if _, _, ok := (comicSpec{}).ReadFuzzy(w, raw, judge.Conn{}, time.Time{}); ok {
		t.Error("another number is another series")
	}
}
