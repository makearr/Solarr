package music_test

import (
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/media/music"
)

// The sidebar lists a library's rows in the order its type declares them.
func TestNavigationOrder(t *testing.T) {
	var labels []string
	for _, level := range (music.Navigation{}).Levels() {
		labels = append(labels, level.Label)
	}
	want := []string{"Artists", "Albums", "Tracks", "Videos", "Collections", "Labels"}
	if !slices.Equal(labels, want) {
		t.Errorf("levels %v, want %v", labels, want)
	}
}
