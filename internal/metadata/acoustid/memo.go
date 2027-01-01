package acoustid

import (
	"strconv"
	"sync"
	"time"

	"github.com/makearr/Solarr/internal/platform/clock"
)

// memoFor and memoSize bound how long and how many answers are kept: enough for the steps of one run to share them.
const (
	memoFor  = 10 * time.Minute
	memoSize = 2000
)

// memo keeps what was answered for a fingerprint, so a later step of the same run does not ask again.
type memo struct {
	clock   clock.Clock
	mu      sync.Mutex
	answers map[string]remembered
}

type remembered struct {
	matches []Match
	at      time.Time
}

func memoKey(query Query, meta string) string {
	return meta + "\x00" + strconv.Itoa(int(query.Duration.Seconds())) + "\x00" + query.Fingerprint
}

func (m *memo) recall(query Query, meta string) ([]Match, bool) {
	if m == nil {
		return nil, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	found, ok := m.answers[memoKey(query, meta)]
	if !ok || m.clock.Now().Sub(found.at) > memoFor {
		return nil, false
	}
	return found.matches, true
}

func (m *memo) keep(query Query, meta string, matches []Match) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.answers) >= memoSize || m.answers == nil {
		m.answers = map[string]remembered{}
	}
	m.answers[memoKey(query, meta)] = remembered{matches: matches, at: m.clock.Now()}
}
