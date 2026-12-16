package works_test

import (
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/media/works"
)

func TestReleaseInstantIsMidnightUTCOfAWholeDayAndZeroOtherwise(t *testing.T) {
	if got, want := works.ReleaseInstant("2021-07-09"), time.Date(2021, 7, 9, 0, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Errorf("a whole day = %v, want %v", got, want)
	}
	for _, partial := range []string{"", "2021", "2021-07", "July"} {
		if got := works.ReleaseInstant(partial); !got.IsZero() {
			t.Errorf("%q = %v, want zero", partial, got)
		}
	}
}
