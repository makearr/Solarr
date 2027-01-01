package comic

import (
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/parsecomic"
)

func TestAVolumeNamesAnIssueOnlyWhereTheIssuesAreVolumes(t *testing.T) {
	collected := []library.SeriesEpisode{{MediaRef: "issue:1", Title: "Volume 1: Dawn"}, {MediaRef: "issue:2", Title: "Book 2"}, {MediaRef: "annual:1", Title: "Extra"}}
	stories := []library.SeriesEpisode{{MediaRef: "issue:1", Title: "Dawn"}, {MediaRef: "issue:2", Title: "Volume 2"}}
	shifted := []library.SeriesEpisode{{MediaRef: "issue:1", Title: "Volume 3"}}
	for name, c := range map[string]struct {
		parts []library.SeriesEpisode
		want  bool
	}{"collected": {collected, true}, "stories": {stories, false}, "another number": {shifted, false}, "empty": {nil, false}} {
		if got := volumeTitled(c.parts); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
	claim := parsecomic.Parse("Night Harbor v02 (Digital)")
	held := heldNumbers(wanted{kind: PartIssue, volumes: true}, claim)
	if !slices.Equal(held, []int{2}) {
		t.Errorf("collected run holds %v", held)
	}
	if held := heldNumbers(wanted{kind: PartIssue}, claim); len(held) != 0 {
		t.Errorf("another series holds %v", held)
	}
}
