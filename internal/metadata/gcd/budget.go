package gcd

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

// ErrSpent means version 2 of the API may not be asked now; version 1 answers instead.
var ErrSpent = errors.New("gcd: version 2 may not be asked now")

// SpentError is ErrSpent with when version 2 may be asked again.
type SpentError struct{ Until time.Time }

func (e *SpentError) Error() string {
	return ErrSpent.Error() + " until " + e.Until.Format(time.RFC3339)
}

// Is makes it ErrSpent.
func (e *SpentError) Is(target error) bool { return target == ErrSpent }

// SourceName is what a silence of comics.org is named by.
const SourceName = "gcd"

// comics.org counts each version by itself: an anonymous caller has 30 requests an hour of each, an account 4000 a day
// of version 1 and 2000 of version 2. The last of ours are a person's.
const (
	perHour        = 28
	reserved       = 10
	plainPerDay    = 3800
	rankedPerDay   = 1900
	dayReserved    = 100
	accountRest    = time.Hour
	maxPause       = time.Hour
	answerKeptFor  = 12 * time.Hour
	maxKeptAnswers = 600
	maxKeptBytes   = 32 << 20
)

const (
	versionPlain = iota
	versionRanked
	versions
)

// Budget counts the requests comics.org allows and keeps its answers. One is shared by every client of the process; it
// is kept in memory, so after a restart the first refusal closes it again.
type Budget struct {
	clock clock.Clock

	mu              sync.Mutex
	asked, signedIn [versions][]time.Time
	refused         [versions]time.Time
	// turned is the account comics.org refused, until turnedUntil.
	turned      string
	turnedUntil time.Time
	answers     map[string]answer
	kept        int
	publishers  map[int]string
}

type answer struct {
	at   time.Time
	body []byte
}

// NewBudget starts with a whole hour's requests.
func NewBudget(c clock.Clock) *Budget { return &Budget{clock: c} }

// take counts one request, or answers when the caller may ask again; an account has its own, daily, count.
func (b *Budget) take(ctx context.Context, version int, account bool) (time.Time, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.clock.Now()
	asked, window, limit, kept := &b.asked[version], time.Hour, perHour, reserved
	if account {
		asked, window, limit, kept = &b.signedIn[version], 24*time.Hour, []int{plainPerDay, rankedPerDay}[version], dayReserved
	}
	*asked = slices.DeleteFunc(*asked, func(at time.Time) bool { return now.Sub(at) >= window })
	if httpx.PriorityFrom(ctx) > httpx.PriorityUser {
		limit -= kept
	}
	if now.Before(b.refused[version]) {
		return b.refused[version], false
	}
	if over := len(*asked) - limit; over >= 0 {
		return (*asked)[over].Add(window), false
	}
	*asked = append(*asked, now)
	return time.Time{}, true
}

// Paused answers until when a scan may ask neither version, false while it may.
func (b *Budget) Paused(account string) (time.Time, bool) {
	signed := b.usable(account) != ""
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.clock.Now()
	var first time.Time
	for version := range versions {
		asked, window, limit := b.asked[version], time.Hour, perHour-reserved
		if signed {
			asked, window, limit = b.signedIn[version], 24*time.Hour, []int{plainPerDay, rankedPerDay}[version]-dayReserved
		}
		asked = slices.DeleteFunc(slices.Clone(asked), func(at time.Time) bool { return now.Sub(at) >= window })
		until := b.refused[version]
		if over := len(asked) - limit; over >= 0 && asked[over].Add(window).After(until) {
			until = asked[over].Add(window)
		}
		if !until.After(now) {
			return time.Time{}, false
		}
		if first.IsZero() || until.Before(first) {
			first = until
		}
	}
	return first, true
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

// heed closes one version for as long as a refusal asks, an hour when it does not say; false for any other failure.
func (b *Budget) heed(version int, err error) (time.Time, bool) {
	var status *httpx.StatusError
	if !errors.As(err, &status) || status.Status != http.StatusTooManyRequests {
		return time.Time{}, false
	}
	pause := status.RetryAfter
	if pause <= 0 {
		pause = maxPause
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.refused[version] = b.clock.Now().Add(min(pause, maxPause))
	return b.refused[version], true
}

// recall answers what an address said lately, so a second file or a rescan asks nothing.
func (b *Budget) recall(address string) ([]byte, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	held, found := b.answers[address]
	if !found || b.clock.Now().Sub(held.at) >= answerKeptFor {
		return nil, false
	}
	return held.body, true
}

func (b *Budget) keep(address string, body []byte) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.answers == nil || len(b.answers) >= maxKeptAnswers || b.kept+len(body) > maxKeptBytes {
		b.answers, b.kept = map[string]answer{}, 0
	}
	b.kept += len(body) - len(b.answers[address].body)
	b.answers[address] = answer{at: b.clock.Now(), body: body}
}

// publisher answers a publisher's name by id, "" where none was read; learn keeps one a series search named.
func (b *Budget) publisher(id int) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.publishers[id]
}

func (b *Budget) learn(id int, name string) {
	if id <= 0 || name == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.publishers == nil || len(b.publishers) >= maxKeptAnswers {
		b.publishers = map[int]string{}
	}
	b.publishers[id] = name
}

// publisherPath is a publisher's version 1 address.
func publisherPath(id int) string { return "publisher/" + strconv.Itoa(id) + "/" }
