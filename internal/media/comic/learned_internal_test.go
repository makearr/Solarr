package comic

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/learned"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/platform/clock"
)

type numberings []learned.Rule

func (n numberings) Lookup(_ context.Context, _ int64, keys []string) ([]learned.Rule, error) {
	var found []learned.Rule
	for _, rule := range n {
		if rule.Key == keys[0] {
			found = append(found, rule)
		}
	}
	return found, nil
}

func (numberings) Applied(context.Context, time.Time, []int64) error { return nil }

func TestTaughtKeys(t *testing.T) {
	rule, ok := NumberingRule("Lantern Wardens/Lantern Wardens 105.cbz", false, 5)
	if !ok {
		t.Fatal("a number unlike the name's teaches nothing")
	}
	if _, ok := NumberingRule("Lantern Wardens/Lantern Wardens 005.cbz", false, 5); ok {
		t.Error("the number the name states teaches a rule")
	}
	rule.ID, rule.Kind, rule.WorkID = 1, learned.KindNumbering, 9
	recall := batch.Recall{Rules: numberings{rule}, Clock: clock.NewFakeAtEpoch()}
	issue := func(number string) []library.PartKey { return []library.PartKey{{MediaRef: "issue:" + number}} }
	taught := func(relPath string, workID int64) []library.PartKey {
		return taughtKeys(context.Background(), recall, 1, workID, relPath, false, nameKeys(relPath, false))
	}
	for name, test := range map[string]struct {
		path string
		work int64
		want []library.PartKey
	}{
		"the series' next file":      {"Lantern Wardens/Lantern Wardens 106.cbz", 9, issue("6")},
		"another series of the name": {"Lantern Wardens/Lantern Wardens 106.cbz", 8, issue("106")},
		"below the first number":     {"Lantern Wardens/Lantern Wardens 050.cbz", 9, issue("50")},
		"another title":              {"Moon Orchard/Moon Orchard 106.cbz", 9, issue("106")},
	} {
		if got := taught(test.path, test.work); !reflect.DeepEqual(got, test.want) {
			t.Errorf("%s: %+v, want %+v", name, got, test.want)
		}
	}
}

func TestStatedKeys_TakeTheKindTheNameReads(t *testing.T) {
	got := statedKeys(nameKeys("Moon Orchard/Moon Orchard v03.cbz", true), []int{4}, true)
	if want := []library.PartKey{{MediaRef: "volume:4"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("volume = %+v", got)
	}
	got = statedKeys(nil, []int{7}, true)
	if want := []library.PartKey{{MediaRef: "chapter:7", AltScheme: AltSchemeChapter, AltRef: "7"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("chapter = %+v", got)
	}
}
