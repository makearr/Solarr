package apiserver

import (
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
)

func TestSubtitlesMissingView_ListsLanguagesInOrderForcedAfterPlainAndSkipsZeroAndOtherCounters(t *testing.T) {
	values := map[string]int64{"works": 9, "subtitles_missing.fr": 2, "subtitles_missing.en.forced": 1, "subtitles_missing.en": 4, "subtitles_missing.de": 0}
	got := subtitlesMissingView(values)
	want := &[]gen.SubtitlesMissing{{Language: "en", Count: 4}, {Language: "en", Forced: true, Count: 1}, {Language: "fr", Count: 2}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("view = %+v, want %+v", got, want)
	}
	if subtitlesMissingView(map[string]int64{"works": 3}) != nil {
		t.Error("a library with no missing counters has a view")
	}
}
