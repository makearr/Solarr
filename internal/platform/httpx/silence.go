package httpx

import (
	"context"
	"errors"
	"sync"
	"time"
)

// Silence is a source that gave no answer, and when it may be asked again; zero Until when it did not say.
type Silence struct {
	Source string
	Until  time.Time
}

// Silences collects the sources that did not answer the calls made under one context: silence is not "nothing found".
type Silences struct {
	mu    sync.Mutex
	until map[string]time.Time
}

type silencesKey struct{}

// Listen answers a context whose unanswered calls are collected.
func Listen(ctx context.Context) (context.Context, *Silences) {
	silences := &Silences{until: map[string]time.Time{}}
	return context.WithValue(ctx, silencesKey{}, silences), silences
}

// Longest is the silent source that has to be waited for longest, false when every source answered.
func (s *Silences) Longest() (Silence, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var longest Silence
	for source, until := range s.until {
		if longest.Source == "" || until.After(longest.Until) || until.Equal(longest.Until) && source < longest.Source {
			longest = Silence{Source: source, Until: until}
		}
	}
	return longest, longest.Source != ""
}

func unheard(ctx context.Context, source string, until time.Time) {
	silences, listening := ctx.Value(silencesKey{}).(*Silences)
	if !listening {
		return
	}
	silences.mu.Lock()
	defer silences.mu.Unlock()
	if held, seen := silences.until[source]; !seen || until.After(held) {
		silences.until[source] = until
	}
}

// Unanswered is the silence collected under ctx so far, false when every source answered or nothing listens.
func Unanswered(ctx context.Context) (Silence, bool) {
	silences, listening := ctx.Value(silencesKey{}).(*Silences)
	if !listening {
		return Silence{}, false
	}
	return silences.Longest()
}

// Tell records under ctx a silence that a call made elsewhere met.
func Tell(ctx context.Context, silence Silence) { unheard(ctx, silence.Source, silence.Until) }

// SilentUntil is when the source behind err may answer again; false when err is an answer rather than silence.
func SilentUntil(err error) (Silence, bool) {
	var paused *PausedError
	var open *OpenError
	var status *StatusError
	switch {
	case errors.As(err, &paused):
		return Silence{Source: paused.Provider, Until: paused.Until}, true
	case errors.As(err, &open):
		return Silence{Source: open.Provider, Until: open.RetryAt}, true
	case errors.As(err, &status) && status.Retryable():
		return Silence{Source: status.Provider}, true
	}
	return Silence{}, false
}

// Heed records the silence of a failure answered from memory, as the call that met it did.
func Heed(ctx context.Context, err error) {
	if silence, ok := SilentUntil(err); ok {
		unheard(ctx, silence.Source, silence.Until)
	}
}

// Rejoin is ctx collecting into silences again.
func Rejoin(ctx context.Context, silences *Silences) context.Context {
	return context.WithValue(ctx, silencesKey{}, silences)
}
