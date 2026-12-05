package app

import (
	"testing"

	"github.com/makearr/Solarr/internal/acquiring/plan"
	"github.com/makearr/Solarr/internal/db/settings"
)

func TestLibraryShareSpreadsTheShareOverTheSplit(t *testing.T) {
	got := libraryShare(7, 2, settings.SearchSplit{New: 2, Gap: 2, Upgrade: 1})
	if want := (plan.LibraryShare{CategoryID: 7, New: 800, Gap: 800, Upgrade: 400}); got != want {
		t.Errorf("libraryShare = %+v, want %+v", got, want)
	}
	for _, empty := range []plan.LibraryShare{libraryShare(7, 0, settings.SearchSplit{New: 1}), libraryShare(7, 3, settings.SearchSplit{})} {
		if empty != (plan.LibraryShare{CategoryID: 7}) {
			t.Errorf("a library with no share or no split = %+v, want no weight", empty)
		}
	}
}
