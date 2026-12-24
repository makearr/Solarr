package media

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/makearr/Solarr/internal/acquiring/dispatch"
	"github.com/makearr/Solarr/internal/acquiring/judge"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/importing/placer"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// FailuresBeforeUnhealthy is how many calls of a capability in a row must fail before it shows as unhealthy; a panic counts at once.
const FailuresBeforeUnhealthy = 3

// ErrRefused marks errors that answer a request rather than report a fault; they never count against a module.
var ErrRefused = errors.New("media: the request was refused")

type refusal struct{ error }

// Is makes a refusal match ErrRefused.
func (refusal) Is(target error) bool { return target == ErrRefused }

// Refusal is a sentinel error that says a request was refused.
func Refusal(text string) error { return &refusal{errors.New(text)} }

// foreignRefusals are refusals declared outside the modules, which cannot mark themselves.
var foreignRefusals = []error{
	context.Canceled, context.DeadlineExceeded, sql.ErrNoRows, library.ErrNoWantedItem, library.ErrMergeRefused, library.ErrWorkGone,
	placer.ErrNoRoot, placer.ErrBlockedContent, judge.ErrNoQualityProfile, dispatch.ErrDecisionNotFound, dispatch.ErrDecisionNotAccepted,
	dispatch.ErrContentBlocklisted, dispatch.ErrPayloadRefused, dispatch.ErrDownloadsPaused, dispatch.ErrNoDownloaderForProtocol, dispatch.ErrInOtherCategory,
}

func refused(err error) bool {
	return errors.Is(err, ErrRefused) || slices.ContainsFunc(foreignRefusals, func(target error) bool { return errors.Is(err, target) })
}

// CapabilityFailure is a module capability that panics or keeps failing, until its next success.
type CapabilityFailure struct {
	Media      Key
	Capability string
	// Cause is the last error, or the panic message.
	Cause string
	Since time.Time
	// Failures is how many calls failed in a row.
	Failures int
	Panicked bool
}

type capabilityKey struct {
	media      Key
	capability string
}

// moduleHealth records the outcome of module capability calls made through Observe.
type moduleHealth struct {
	mutex    sync.Mutex
	clock    clock.Clock
	failures map[capabilityKey]CapabilityFailure
}

// TrackHealth starts recording what Observe sees; a registry that never calls it observes nothing.
func (r *Registry) TrackHealth(clk clock.Clock) {
	r.health = &moduleHealth{clock: clk, failures: map[capabilityKey]CapabilityFailure{}}
}

// Observe runs one call of a module's capability and records the outcome: a success clears the capability, a panic or the
// third failure in a row marks it unhealthy. The error is returned and a panic continues, so the caller's own handling holds.
func (r *Registry) Observe(key Key, capability string, call func() error) error {
	defer func() {
		if recovered := recover(); recovered != nil {
			r.record(key, capability, fmt.Errorf("panic: %v", recovered), true)
			panic(recovered)
		}
	}()
	err := call()
	r.record(key, capability, err, false)
	return err
}

func (r *Registry) record(key Key, capability string, err error, panicked bool) {
	if r == nil || r.health == nil {
		return
	}
	health := r.health
	health.mutex.Lock()
	defer health.mutex.Unlock()
	id := capabilityKey{key, capability}
	if err == nil {
		delete(health.failures, id)
		return
	}
	if refused(err) {
		return
	}
	failure, known := health.failures[id]
	if !known {
		failure = CapabilityFailure{Media: key, Capability: capability, Since: health.clock.Now()}
	}
	failure.Failures++
	failure.Cause, failure.Panicked = err.Error(), failure.Panicked || panicked
	health.failures[id] = failure
}

// Unhealthy lists the capabilities that panicked or failed FailuresBeforeUnhealthy times in a row, oldest first.
func (r *Registry) Unhealthy() []CapabilityFailure {
	if r == nil || r.health == nil {
		return nil
	}
	r.health.mutex.Lock()
	defer r.health.mutex.Unlock()
	var out []CapabilityFailure
	for _, failure := range r.health.failures {
		if failure.Panicked || failure.Failures >= FailuresBeforeUnhealthy {
			out = append(out, failure)
		}
	}
	sort.Slice(out, func(a, b int) bool {
		if !out[a].Since.Equal(out[b].Since) {
			return out[a].Since.Before(out[b].Since)
		}
		return out[a].Media+Key(out[a].Capability) < out[b].Media+Key(out[b].Capability)
	})
	return out
}

// ObservedJobs wraps the handlers a module registers so that each run counts for the module's health.
func (r *Registry) ObservedJobs(key Key, register JobRegistrar) JobRegistrar {
	return func(definition jobs.Definition, handler jobs.Handler) error {
		observed := jobs.HandlerFunc(func(ctx context.Context, job jobs.Job) error {
			return r.Observe(key, "job "+string(definition.Type), func() error { return handler.Run(ctx, job) })
		})
		return register(definition, observed)
	}
}
