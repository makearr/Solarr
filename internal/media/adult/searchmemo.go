package adult

import (
	"context"
	"maps"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/makearr/Solarr/internal/platform/clock"
)

// searchMemoTTL keeps a lookup for the scan around it: a search is asked again word for word when the scene is added.
const searchMemoTTL = time.Hour

// searchMemoEntries bounds the memory a long scan holds; at the bound what has expired goes, or everything.
const searchMemoEntries = 4096

// memoCatalog names the walked catalogs, up to 25,000 titles each, so the memo holds memoCatalogs of them only.
const (
	memoCatalog  = "catalog"
	memoCatalogs = 16
)

// SearchMemo remembers provider searches, the empty answers too: a scene's lookup asks each provider the same words
// several times, and at about 12 requests per file a provider's rate is what limits an adult scan (2026-11-01).
type SearchMemo struct {
	clock clock.Clock

	mu      sync.Mutex
	answers map[string]memoAnswer
	// swept is when the expired answers were last dropped.
	swept time.Time
	// catalogs are the keys of the catalogs held, the oldest first.
	catalogs []string
}

type memoAnswer struct {
	value   any
	expires time.Time
}

// NewSearchMemo builds an empty memo.
func NewSearchMemo(cl clock.Clock) *SearchMemo {
	return &SearchMemo{clock: cl, answers: map[string]memoAnswer{}, swept: cl.Now()}
}

func (m *SearchMemo) get(key string) (any, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	answer, found := m.answers[key]
	if !found || !answer.expires.After(m.clock.Now()) {
		return nil, false
	}
	return answer.value, true
}

func (m *SearchMemo) put(key string, value any) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.putLocked(key, value)
}

func (m *SearchMemo) putLocked(key string, value any) {
	now := m.clock.Now()
	if len(m.answers) >= searchMemoEntries || now.Sub(m.swept) >= searchMemoTTL {
		m.swept = now
		maps.DeleteFunc(m.answers, func(_ string, answer memoAnswer) bool { return !answer.expires.After(now) })
		if len(m.answers) >= searchMemoEntries {
			clear(m.answers)
		}
	}
	m.answers[key] = memoAnswer{value: value, expires: now.Add(searchMemoTTL)}
}

// keepCatalog remembers a walked catalog, forgetting the oldest one over the bound. A nil memo keeps nothing.
func (m *SearchMemo) keepCatalog(key string, walked WalkedCatalog) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	key = memoCatalog + "\x00" + key
	m.catalogs = append(slices.DeleteFunc(m.catalogs, func(held string) bool { return held == key }), key)
	if len(m.catalogs) > memoCatalogs {
		delete(m.answers, m.catalogs[0])
		m.catalogs = slices.Delete(m.catalogs, 0, 1)
	}
	m.putLocked(key, walked)
}

// memoized answers ask, or what it answered within the hour; a failure is not kept. A nil memo always asks.
func memoized[T any](ctx context.Context, memo *SearchMemo, provider, term string, ask func() (T, error)) (T, error) {
	if memo == nil {
		return ask()
	}
	key := provider + "\x00" + term
	if held, found := memo.get(key); found {
		if value, typed := held.(T); typed {
			return value, nil
		}
	}
	value, err := ask()
	if err == nil && ctx.Err() == nil {
		memo.put(key, value)
	}
	return value, err
}

// limitedTerm keeps a search with another limit than searchLimit apart: the shorter answer would cut the longer one.
func limitedTerm(term string, limit int) string {
	if limit == searchLimit {
		return term
	}
	return term + "\x00" + strconv.Itoa(limit)
}

// memoHeld is the remembered answer to a provider's term, when one of that kind is held.
func memoHeld[T any](memo *SearchMemo, provider, term string) (T, bool) {
	var none T
	if memo == nil {
		return none, false
	}
	held, found := memo.get(provider + "\x00" + term)
	if !found {
		return none, false
	}
	value, typed := held.(T)
	return value, typed
}

// memoHolds says the memo has an answer for the words, so asking would cost nothing.
func memoHolds(memo *SearchMemo, provider, term string) bool {
	if memo == nil {
		return false
	}
	_, found := memo.get(provider + "\x00" + term)
	return found
}

// memoStore keeps an answer fetched elsewhere (a batch's) as if the words had been asked on their own.
func memoStore[T any](memo *SearchMemo, provider, term string, value T) {
	if memo != nil {
		memo.put(provider+"\x00"+term, value)
	}
}
