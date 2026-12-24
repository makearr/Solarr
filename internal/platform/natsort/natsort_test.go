package natsort_test

import (
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/platform/natsort"
)

func TestCompareNumbersNamesAsAPersonDoesWhateverTheirCase(t *testing.T) {
	names := []string{"Part 10", "part 2", "Part 1", "A2", "a10", "a1", "Part 02", "Part", "Part 2b"}
	slices.SortFunc(names, natsort.Compare)
	if want := []string{"a1", "A2", "a10", "Part", "Part 1", "Part 02", "part 2", "Part 2b", "Part 10"}; !slices.Equal(names, want) {
		t.Errorf("order = %q, want %q", names, want)
	}
	if natsort.Compare("Part 1", "Part 1") != 0 {
		t.Error("a name differs from itself")
	}
}
