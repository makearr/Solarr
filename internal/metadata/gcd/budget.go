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

// comics.org allows an anonymous caller 30 version 2 requests an hour and an account 2000 a day; the last of ours are a person's.
const (
	rankedPerHour     = 28
	rankedReserved    = 10
	rankedPerDay      = 1900
	rankedDayReserved = 100
	// accountRest is how long a refused account is left alone, unless it is changed.
	accountRest = time.Hour
)

// Budget counts the version 2 requests of the last hour. One is shared by every client of the process; it is kept in
// memory, so after a restart the first refusal closes it again.
type Budget struct {
	clock clock.Clock

	mu              sync.Mutex
	asked, signedIn []time.Time
	refused         time.Time
	// turned is the account comics.org refused, until turnedUntil.
	turned      string
	turnedUntil time.Time
}

// NewBudget starts with a whole hour's requests.
func NewBudget(c clock.Clock) *Budget { return &Budget{clock: c} }

// take counts one request, or says there is none left for this caller; an account has its own, daily, count.
func (b *Budget) take(ctx context.Context, account bool) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.clock.Now()
	asked, window, limit, reserved := &b.asked, time.Hour, rankedPerHour, rankedReserved
	if account {
		asked, window, limit, reserved = &b.signedIn, 24*time.Hour, rankedPerDay, rankedDayReserved
	}
	*asked = slices.DeleteFunc(*asked, func(at time.Time) bool { return now.Sub(at) >= window })
	if httpx.PriorityFrom(ctx) > httpx.PriorityUser {
		limit -= reserved
	}
	if now.Before(b.refused) || len(*asked) >= limit {
		return false
	}
	*asked = append(*asked, now)
	return true
}

// usable answers the account unless it was lately refused.
func (b *Budget) usable(account string) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if account == b.turned && b.clock.Now().Before(b.turnedUntil) {
		return ""
	}
	return account
}

// turnAway notes a refused account, accept one that was taken.
func (b *Budget) turnAway(account string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.turned, b.turnedUntil = account, b.clock.Now().Add(accountRest)
}

func (b *Budget) accept(account string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if account == b.turned {
		b.turned = ""
	}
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
