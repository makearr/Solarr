package monitoring

import (
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/statistics"
)

// Invariant 57: a library's statistics come from the rollup alone, so the reader holds nothing it could aggregate live.
func TestStatisticsReaderHoldsOnlyTheRollup(t *testing.T) {
	reader := reflect.TypeFor[Statistics]()
	if reader.NumField() != 1 || reader.Field(0).Type != reflect.TypeFor[statistics.Rollup]() {
		t.Errorf("Statistics has fields besides the rollup: %v; a live aggregate must not reach a request", reader)
	}
}
