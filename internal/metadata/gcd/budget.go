package gcd

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

// ErrSpent means version 2 of the API may not be asked now; version 1 answers instead.
var ErrSpent = errors.New("gcd: the hour's version 2 requests are spent")

// comics.org allows an anonymous caller 30 version 2 requests an hour; the last ten of ours are a person's.
const (
	rankedPerHour  = 28
	rankedReserved = 10
)

// Budget counts the version 2 requests of the last hour. One is shared by every client of the process; it is kept in
// memory, so after a restart the first refusal closes it again.
type Budget struct {
	clock clock.Clock

	mu      sync.Mutex
	asked   []time.Time
	refused time.Time
}

// NewBudget starts with a whole hour's requests.
func NewBudget(c clock.Clock) *Budget { return &Budget{clock: c} }

// take counts one request, or says there is none left for this caller.
func (b *Budget) take(ctx context.Context) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.clock.Now()
	b.asked = slices.DeleteFunc(b.asked, func(at time.Time) bool { return now.Sub(at) >= time.Hour })
	limit := rankedPerHour
	if httpx.PriorityFrom(ctx) > httpx.PriorityUser {
		limit -= rankedReserved
	}
	if now.Before(b.refused) || len(b.asked) >= limit {
		return false
	}
	b.asked = append(b.asked, now)
	return true
}

// heed closes the budget for as long as a refusal asks, an hour when it does not say.
func (b *Budget) heed(err error) {
	var status *httpx.StatusError
	if !errors.As(err, &status) || status.Status != http.StatusTooManyRequests {
		return
	}
	pause := status.RetryAfter
	if pause <= 0 {
		pause = time.Hour
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.refused = b.clock.Now().Add(min(pause, time.Hour))
}
