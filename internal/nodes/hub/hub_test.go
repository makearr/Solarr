package hub_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/nodes"
	"github.com/makearr/Solarr/internal/nodes/hub"
	"github.com/makearr/Solarr/internal/nodes/runner"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

const node = 7

func newHub(fake *clock.Fake) *hub.Hub {
	return hub.New(hub.Config{
		Clock: fake, FS: fsx.NewOS(), Roots: func() map[int64]string { return map[int64]string{1: "/library"} },
		Waits: func() (time.Duration, time.Duration, time.Duration) {
			return 25 * time.Second, 45 * time.Second, 180 * time.Second
		},
		QuickHash: func(string, int64) (string, error) { return "", nil },
		Changed:   func() {},
		Seen:      func(int64, time.Time) {},
	})
}

type running struct {
	call *runner.ReadTags
	done chan error
}

func run(ctx context.Context, h *hub.Hub, id string) running {
	call := &runner.ReadTags{Refs: []nodes.Ref{{Root: 1, Rel: "a.flac"}}}
	r := running{call: call, done: make(chan error, 1)}
	go func() {
		r.done <- h.Runner(node).Run(ctx, nodes.Errand{ID: id, Kind: nodes.KindTagsRead, Group: nodes.GroupScan, Work: call})
	}()
	return r
}

func poll(t *testing.T, h *hub.Hub, held ...hub.Held) hub.Orders {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	orders, err := h.Poll(ctx, node, hub.Poll{Running: held}, true)
	if err != nil {
		t.Fatalf("poll: %v", err)
	}
	return orders
}

// quietPoll is a poll with nothing to say to it: it is cut off once it has been noted.
func quietPoll(t *testing.T, h *hub.Hub, held ...hub.Held) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	_, _ = h.Poll(ctx, node, hub.Poll{Running: held}, true)
}

func answer(t *testing.T) []byte {
	t.Helper()
	data, err := runner.EncodeAnswer(&runner.ReadTags{Out: []mediatool.Probe{{Measured: mediatool.Measured{FormatName: "flac"}}}})
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func finished(t *testing.T, r running) error {
	t.Helper()
	select {
	case err := <-r.done:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("the errand did not end")
		return nil
	}
}

func stillRunning(t *testing.T, r running) {
	t.Helper()
	select {
	case err := <-r.done:
		t.Fatalf("the errand ended early: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestHub_AnErrandGoesOutAndItsAnswerComesBack(t *testing.T) {
	h := newHub(clock.NewFakeAtEpoch())
	r := run(t.Context(), h, "tags:1")
	orders := poll(t, h)
	if len(orders.Errands) != 1 || orders.Errands[0].ID != "tags:1" || orders.Errands[0].Kind != nodes.KindTagsRead {
		t.Fatalf("orders = %+v", orders)
	}
	if err := h.Result(orders.Errands[0].Token, answer(t), nil); err != nil {
		t.Fatal(err)
	}
	if err := finished(t, r); err != nil || len(r.call.Out) != 1 || r.call.Out[0].Measured.FormatName != "flac" {
		t.Errorf("err = %v, out = %+v", err, r.call.Out)
	}
}

func TestHub_ShortOutageKeepsTheWorkAndALongOneRefusesTheLateResult(t *testing.T) {
	fake := clock.NewFakeAtEpoch()
	h := newHub(fake)
	r := run(t.Context(), h, "tags:1")
	token := poll(t, h).Errands[0].Token

	fake.Advance(60 * time.Second)
	h.Sweep()
	stillRunning(t, r)
	if got := h.Status(node).Presence; got != nodes.Unreachable {
		t.Errorf("presence = %s", got)
	}

	fake.Advance(121 * time.Second)
	h.Sweep()
	if err := finished(t, r); !errors.Is(err, nodes.ErrLost) {
		t.Errorf("err = %v", err)
	}
	if err := h.Result(token, answer(t), nil); !errors.Is(err, hub.ErrStale) {
		t.Errorf("late result: %v", err)
	}
	if len(r.call.Out) != 0 {
		t.Errorf("the late result was applied: %+v", r.call.Out)
	}
}

func TestHub_AnErrandTheNodeNoLongerNamesIsLost(t *testing.T) {
	h := newHub(clock.NewFakeAtEpoch())
	r := run(t.Context(), h, "tags:1")
	poll(t, h)
	quietPoll(t, h)
	if err := finished(t, r); !errors.Is(err, nodes.ErrLost) {
		t.Errorf("err = %v", err)
	}
}

func TestHub_AfterARestartTheWorkIsTakenOverWithoutSendingItAgain(t *testing.T) {
	h := newHub(clock.NewFakeAtEpoch())
	quietPoll(t, h, hub.Held{Token: "old", ID: "tags:1"})
	if _, err := h.Owner("old"); !errors.Is(err, hub.ErrNotYet) {
		t.Errorf("before anybody asks: %v", err)
	}
	r := run(t.Context(), h, "tags:1")
	for range 100 {
		if _, err := h.Owner("old"); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if owner, err := h.Owner("old"); err != nil || owner != node {
		t.Fatalf("owner = %d, %v", owner, err)
	}
	if err := h.Result("old", answer(t), nil); err != nil {
		t.Fatal(err)
	}
	if err := finished(t, r); err != nil {
		t.Errorf("err = %v", err)
	}
}

func TestHub_WorkNobodyAsksForAgainIsCancelled(t *testing.T) {
	fake := clock.NewFakeAtEpoch()
	h := newHub(fake)
	quietPoll(t, h, hub.Held{Token: "old", ID: "tags:1"})
	fake.Advance(121 * time.Second)
	h.Sweep()
	// The sweep also judges the node offline by now, so it polls again first.
	orders := poll(t, h, hub.Held{Token: "old", ID: "tags:1"})
	if len(orders.Cancel) != 1 || orders.Cancel[0] != "old" {
		t.Errorf("cancel = %v", orders.Cancel)
	}
}

func TestHub_ACancelledJobCancelsItsErrand(t *testing.T) {
	h := newHub(clock.NewFakeAtEpoch())
	ctx, cancel := context.WithCancel(t.Context())
	r := run(ctx, h, "tags:1")
	token := poll(t, h).Errands[0].Token
	cancel()
	if err := finished(t, r); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
	if orders := poll(t, h); len(orders.Cancel) != 1 || orders.Cancel[0] != token {
		t.Errorf("cancel = %v", orders.Cancel)
	}
}

// G7: a node that may not work is told nothing, whatever waits for it.
func TestHub_ANodeThatMayNotWorkIsGivenNothing(t *testing.T) {
	h := newHub(clock.NewFakeAtEpoch())
	r := run(t.Context(), h, "tags:1")
	for range 100 {
		if len(h.Working(node)) == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	orders, err := h.Poll(t.Context(), node, hub.Poll{}, false)
	if err != nil || len(orders.Errands) != 0 {
		t.Errorf("orders = %+v, %v", orders, err)
	}
	stillRunning(t, r)
}

// G8: a node reads only the files of the errands it holds.
func TestHub_InputsAreThoseOfTheErrand(t *testing.T) {
	h := newHub(clock.NewFakeAtEpoch())
	run(t.Context(), h, "tags:1")
	token := poll(t, h).Errands[0].Token
	if got, err := h.Input(token, "ref-0"); err != nil || got != "/library/a.flac" {
		t.Errorf("input = %q, %v", got, err)
	}
	for _, c := range []struct{ token, name string }{{token, "ref-1"}, {token, "ref--1"}, {token, "cover-0"}, {"other", "ref-0"}} {
		if _, err := h.Input(c.token, c.name); !errors.Is(err, hub.ErrStale) {
			t.Errorf("%s %s: %v", c.token, c.name, err)
		}
	}
}
