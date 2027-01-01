package batch

import (
	"context"
	"sync"

	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

// Heard keeps what identifying each unit of an import found out beside its match: the sources that stayed silent, and
// the correction that said what it is.
type Heard struct {
	mu    sync.Mutex
	units map[string]*httpx.Silences
	said  map[string]model.Identification
}

type heardKey struct{}

// Listen answers a context under which every matcher's silent sources are kept by unit.
func Listen(ctx context.Context) (context.Context, *Heard) {
	heard := &Heard{units: map[string]*httpx.Silences{}, said: map[string]model.Identification{}}
	return context.WithValue(ctx, heardKey{}, heard), heard
}

func unitID(unit inspect.Unit) string {
	if len(unit.Media) == 0 {
		return unit.Directory
	}
	return unit.Directory + "\x00" + unit.Media[0].RelPath
}

// Listening is ctx for the calls made about one unit.
func Listening(ctx context.Context, unit inspect.Unit) context.Context {
	heard, listening := ctx.Value(heardKey{}).(*Heard)
	if !listening {
		return ctx
	}
	heard.mu.Lock()
	defer heard.mu.Unlock()
	key := unitID(unit)
	// A unit asked again keeps what stayed silent the first time.
	if silences := heard.units[key]; silences != nil {
		return httpx.Rejoin(ctx, silences)
	}
	ctx, heard.units[key] = httpx.Listen(ctx)
	return ctx
}

// Silent is the source the unit still waits for, false when all answered.
func (h *Heard) Silent(unit inspect.Unit) (httpx.Silence, bool) {
	h.mu.Lock()
	silences := h.units[unitID(unit)]
	h.mu.Unlock()
	if silences == nil {
		return httpx.Silence{}, false
	}
	return silences.Longest()
}

// NoteCorrected keeps that a correction said what the unit is.
func NoteCorrected(ctx context.Context, unit inspect.Unit, said model.Identification) {
	heard, listening := ctx.Value(heardKey{}).(*Heard)
	if !listening {
		return
	}
	heard.mu.Lock()
	defer heard.mu.Unlock()
	heard.said[unitID(unit)] = said
}

// Corrected is the correction's reading of the unit, false when none said what it is.
func (h *Heard) Corrected(unit inspect.Unit) (model.Identification, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	said, found := h.said[unitID(unit)]
	return said, found
}
