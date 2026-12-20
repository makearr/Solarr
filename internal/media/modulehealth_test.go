package media_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/platform/clock"
)

type healthModule struct{ key media.Key }

func (m healthModule) Descriptor() media.Descriptor { return media.Descriptor{Key: m.key} }

func newHealthRegistry(t *testing.T) (*media.Registry, *clock.Fake) {
	t.Helper()
	registry, err := media.NewRegistry(healthModule{key: "tv"}, healthModule{key: "movie"})
	if err != nil {
		t.Fatal(err)
	}
	fake := clock.NewFakeAtEpoch()
	registry.TrackHealth(fake)
	return registry, fake
}

// A capability that keeps failing shows as unhealthy with its cause, and clears at its next success.
func TestObserve_ACapabilityThatKeepsFailingIsUnhealthyUntilItsNextSuccess(t *testing.T) {
	registry, fake := newHealthRegistry(t)
	boom := errors.New("provider says no")
	since := fake.Now()
	for range media.FailuresBeforeUnhealthy - 1 {
		if err := registry.Observe("tv", "refresh", func() error { return boom }); !errors.Is(err, boom) {
			t.Fatalf("Observe hid the error: %v", err)
		}
	}
	if got := registry.Unhealthy(); len(got) != 0 {
		t.Fatalf("two failures in a row are unhealthy already: %+v", got)
	}
	fake.Advance(time.Minute)
	_ = registry.Observe("tv", "refresh", func() error { return boom })
	want := []media.CapabilityFailure{{Media: "tv", Capability: "refresh", Cause: "provider says no", Since: since, Failures: 3}}
	if got := registry.Unhealthy(); len(got) != 1 || got[0] != want[0] {
		t.Fatalf("unhealthy = %+v, want %+v", got, want)
	}
	if err := registry.Observe("tv", "refresh", func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if got := registry.Unhealthy(); len(got) != 0 {
		t.Errorf("a success left %+v unhealthy", got)
	}
}

// A panic is unhealthy at once, is not swallowed, and does not mark another module's capability.
func TestObserve_APanicIsUnhealthyAtOnceAndKeepsPanicking(t *testing.T) {
	registry, _ := newHealthRegistry(t)
	func() {
		defer func() {
			if recover() == nil {
				t.Error("the panic was swallowed")
			}
		}()
		_ = registry.Observe("movie", "job movie.scan", func() error { panic("bad index") })
	}()
	_ = registry.Observe("tv", "refresh", func() error { return errors.New("once") })
	got := registry.Unhealthy()
	if len(got) != 1 || got[0].Media != "movie" || !got[0].Panicked || got[0].Cause != "panic: bad index" {
		t.Errorf("unhealthy = %+v, want one panicked movie capability", got)
	}
}

// A cancelled call is no fault of the module.
func TestObserve_ACancelledCallIsNotAFailure(t *testing.T) {
	registry, _ := newHealthRegistry(t)
	for range 5 {
		_ = registry.Observe("tv", "refresh", func() error { return context.Canceled })
	}
	if got := registry.Unhealthy(); len(got) != 0 {
		t.Errorf("cancellations made %+v unhealthy", got)
	}
}
