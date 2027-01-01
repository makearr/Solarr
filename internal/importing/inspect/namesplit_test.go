package inspect_test

import (
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/importing/inspect"
)

func TestNameSplitKeepsEachFilmsSubtitles(t *testing.T) {
	tr := newTree(t, "Both/Harbour.mkv", "Both/Lantern.mkv", "Both/Harbour.en.srt", "Both/Lantern.en.srt", "Both/notes.nfo")
	split := func(relPaths []string) (inspect.TagGroups, bool) {
		grouped := inspect.TagGroups{}
		for index := range relPaths {
			grouped.Groups = append(grouped.Groups, []int{index})
			grouped.Signals = append(grouped.Signals, inspect.Signal{Kind: inspect.SignalNameReading})
		}
		return grouped, true
	}
	var got [][]string
	for _, unit := range runTagged(t, tr, split) {
		var names []string
		for _, other := range unit.Other {
			names = append(names, other.RelPath)
		}
		slices.Sort(names)
		got = append(got, names)
	}
	want := [][]string{{"Both/Harbour.en.srt", "Both/notes.nfo"}, {"Both/Lantern.en.srt", "Both/notes.nfo"}}
	if !slices.EqualFunc(got, want, slices.Equal) {
		t.Errorf("others %v, want %v", got, want)
	}
}
