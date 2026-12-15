package metacache

import (
	"testing"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

func TestWritePriority_FollowsTheRequestsOwn(t *testing.T) {
	cases := map[httpx.Priority]store.Priority{
		httpx.PriorityUser:       store.PrioInteractive,
		httpx.PriorityFresh:      store.PrioNormal,
		httpx.PriorityBackground: store.PrioBulk,
	}
	for request, want := range cases {
		if got := writePriority(request); got != want {
			t.Errorf("writePriority(%d) = %d, want %d", request, got, want)
		}
	}
}
