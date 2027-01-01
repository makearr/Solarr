package comic

import (
	"context"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/acquiring/indexer"
	"github.com/makearr/Solarr/internal/acquiring/judge"
	"github.com/makearr/Solarr/internal/identify/parsecomic"
)

func TestAReleaseOfASeriesNamedWithAYearIsRead(t *testing.T) {
	named := wanted{kind: PartIssue, title: "Night Harbor 1989", year: 2019, missing: map[int]string{1: ""}, names: map[string]bool{"nightharbor1989": true}}
	plain := wanted{kind: PartIssue, title: "Night Harbor", year: 1989, missing: map[int]string{1: ""}, names: map[string]bool{"nightharbor": true}}
	raw := indexer.RawItem{Title: "Night Harbor 1989 001", SizeBytes: 50 << 20}
	for _, c := range []struct {
		name string
		w    wanted
		want bool
	}{{"the year is the name's", named, true}, {"the year is the run's", plain, true}} {
		if _, ok := (comicSpec{}).Read(c.w, raw, judge.Conn{}, time.Time{}); ok != c.want {
			t.Errorf("%s: wanted %v, got %v", c.name, c.want, ok)
		}
	}
}

func TestEvidenceKeepsTheNameWithItsYear(t *testing.T) {
	got := EvidenceOf(nil, parsecomic.Parse("Night Harbor 1989 001"))
	if got.Series != "Night Harbor" || got.Year != 1989 || got.SeriesWithYear != "Night Harbor 1989" {
		t.Errorf("evidence = %q %d %q", got.Series, got.Year, got.SeriesWithYear)
	}
}

func TestAYearIsPartOfTheNameWhereASourceSaysSo(t *testing.T) {
	memo := &SearchMemo{}
	r := Resolver{Searched: memo}
	ev := Evidence{Series: "Night Harbor", Year: 1989, SeriesWithYear: "Night Harbor 1989"}
	memo.keep("1|"+titleKey("Night Harbor 1989"), searchAnswer{found: []Candidate{{Title: "Night Harbor 1989"}}})
	if got := r.yearInName(context.Background(), 1, ev); got.Series != "Night Harbor 1989" || got.Year != 0 {
		t.Errorf("listed: %q %d", got.Series, got.Year)
	}
	memo.keep("1|"+titleKey("Night Harbor 1989"), searchAnswer{found: []Candidate{{Title: "Night Harbor"}}})
	if got := r.yearInName(context.Background(), 1, ev); got.Series != "Night Harbor" || got.Year != 1989 {
		t.Errorf("not listed: %q %d", got.Series, got.Year)
	}
}
