package arrlink

import (
	"errors"
	"testing"

	"github.com/makearr/Solarr/internal/api/apiserver"
)

// The zero Cache would panic on any read, so a pass proves the guard sits before every lookup.
func TestArrSync_SafeModeSendsNothingToAnArr(t *testing.T) {
	safe := ArrSync{SafeMode: true}
	if _, err := safe.PushMonitoring(t.Context(), 1); !errors.Is(err, ErrSafeMode) {
		t.Errorf("PushMonitoring = %v, want ErrSafeMode", err)
	}
	if err := safe.Added(t.Context(), apiserver.AddedWork{Kind: "movie", Provider: "tmdb", ExternalID: "603"}); err != nil {
		t.Errorf("Added = %v, want nothing done", err)
	}
}
