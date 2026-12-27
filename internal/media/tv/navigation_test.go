package tv_test

import (
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/media/tv"
)

// The sidebar lists a library's rows in the order its type declares them.
func TestNavigationNamesOrganisationsByKind(t *testing.T) {
	for kind, want := range map[string][]string{
		"series": {"Series", "Cast", "Collections", "Networks", "Crossovers"},
		"anime":  {"Series", "Cast", "Collections", "Studios", "Crossovers"},
	} {
		var labels []string
		for _, level := range model.LevelsOfKind(tv.Navigation{}.Levels(), kind) {
			labels = append(labels, level.Label)
		}
		if !slices.Equal(labels, want) {
			t.Errorf("%s: levels %v, want %v", kind, labels, want)
		}
	}
}
