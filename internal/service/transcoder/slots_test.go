package transcoder_test

import (
	"maps"
	"sync"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/service/transcoder"
)

type fakeProcess struct {
	mu     sync.Mutex
	paused bool
}

func (*fakeProcess) Wait() error { return nil }
func (p *fakeProcess) Pause() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.paused = true
	return nil
}
func (p *fakeProcess) Resume() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.paused = false
	return nil
}
func (p *fakeProcess) Paused() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.paused
}

type limitsBox struct {
	mu      sync.Mutex
	normal  map[transcoder.Lane]int
	playing map[transcoder.Lane]int
	viewers int
}

func (b *limitsBox) set(normal int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.normal[transcoder.LaneCPU] = normal
}

func (b *limitsBox) slots() *transcoder.Slots {
	return transcoder.NewSlots(func(playing bool) map[transcoder.Lane]int {
		b.mu.Lock()
		defer b.mu.Unlock()
		if playing {
			return b.playing
		}
		return b.normal
	}, func() int { b.mu.Lock(); defer b.mu.Unlock(); return b.viewers }, clock.NewFakeAtEpoch())
}

func newBox() *limitsBox {
	return &limitsBox{normal: map[transcoder.Lane]int{transcoder.LaneCPU: 2, transcoder.LaneGPU: 3, transcoder.LaneAudio: 7}, playing: map[transcoder.Lane]int{transcoder.LaneCPU: 0, transcoder.LaneGPU: 1, transcoder.LaneAudio: 2}}
}

func TestSlots_AcquireStopsAtTheLimitAndReleaseGivesTheSlotBackOnce(t *testing.T) {
	slots := newBox().slots()
	first, ok1 := slots.Acquire(transcoder.LaneCPU)
	_, ok2 := slots.Acquire(transcoder.LaneCPU)
	if _, ok3 := slots.Acquire(transcoder.LaneCPU); !ok1 || !ok2 || ok3 {
		t.Fatalf("acquire = %v %v %v, want two of two then refused", ok1, ok2, ok3)
	}
	if free := slots.Free().Lanes; free[transcoder.LaneCPU] != 0 || free[transcoder.LaneGPU] != 3 || free[transcoder.LaneAudio] != 7 {
		t.Errorf("free = %v", free)
	}
	first()
	first()
	if free := slots.Free().Lanes; free[transcoder.LaneCPU] != 1 {
		t.Errorf("a double release freed %d slots", free[transcoder.LaneCPU])
	}
}

func TestSlots_GovernPausesTheYoungestOverTheLimitAndResumesTheOldestWhenItGrows(t *testing.T) {
	box := newBox()
	slots := box.slots()
	oldest, middle, youngest := &fakeProcess{}, &fakeProcess{}, &fakeProcess{}
	for _, process := range []*fakeProcess{oldest, middle, youngest} {
		slots.Track(transcoder.LaneCPU, process)
	}
	box.set(1)
	slots.Govern()
	if oldest.Paused() || !middle.Paused() || !youngest.Paused() {
		t.Fatalf("limit 1: paused = %v %v %v, want only the oldest running", oldest.Paused(), middle.Paused(), youngest.Paused())
	}
	box.set(2)
	slots.Govern()
	if oldest.Paused() || middle.Paused() || !youngest.Paused() {
		t.Fatalf("limit 2: paused = %v %v %v, want the oldest paused one resumed", oldest.Paused(), middle.Paused(), youngest.Paused())
	}
	box.set(0)
	slots.Govern()
	if !oldest.Paused() || !middle.Paused() || !youngest.Paused() {
		t.Error("limit 0 must pause all")
	}
}

func TestSlots_AViewerSwitchesToThePlaybackLimitsAndUntrackForgetsAProcess(t *testing.T) {
	box := newBox()
	slots := box.slots()
	one, two := &fakeProcess{}, &fakeProcess{}
	slots.Track(transcoder.LaneCPU, one)
	forget := slots.Track(transcoder.LaneCPU, two)
	box.mu.Lock()
	box.viewers = 1
	box.mu.Unlock()
	slots.Govern()
	if !one.Paused() || !two.Paused() {
		t.Fatal("while a viewer converts the cpu limit is 0")
	}
	if _, ok := slots.Acquire(transcoder.LaneCPU); ok {
		t.Error("acquired a cpu slot at playback limit 0")
	}
	box.mu.Lock()
	box.viewers = 0
	box.mu.Unlock()
	forget()
	slots.Govern()
	if one.Paused() || !two.Paused() {
		t.Errorf("after the viewer left: paused = %v %v; want the tracked one resumed and the forgotten one left alone", one.Paused(), two.Paused())
	}
}

func TestSlots_RunGovernsOnTheClockTick(t *testing.T) {
	box := newBox()
	fake := clock.NewFakeAtEpoch()
	slots := transcoder.NewSlots(func(bool) map[transcoder.Lane]int { return box.normal }, func() int { return 0 }, fake)
	process := &fakeProcess{}
	slots.Track(transcoder.LaneCPU, process)
	box.set(0)
	done := make(chan struct{})
	go func() { slots.Run(t.Context()); close(done) }()
	fake.BlockUntilWaiters(1)
	fake.Advance(5 * time.Second)
	deadline := time.Now().Add(2 * time.Second)
	for !process.Paused() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if !process.Paused() {
		t.Error("the tick did not govern")
	}
}

func fixedSlots(limits map[transcoder.Lane]int) *transcoder.Slots {
	return transcoder.NewSlots(func(bool) map[transcoder.Lane]int { return maps.Clone(limits) }, func() int { return 0 }, clock.NewFakeAtEpoch())
}

func TestSlots_AFullProcessorLaneLeavesTheGPUItsPlaces(t *testing.T) {
	slots := fixedSlots(map[transcoder.Lane]int{transcoder.LaneCPU: 1, transcoder.LaneGPU: 2, transcoder.LaneAudio: 1})
	for _, c := range []struct {
		lane transcoder.Lane
		ok   bool
	}{
		{transcoder.LaneCPU, true}, {transcoder.LaneCPU, false}, {transcoder.LaneGPU, true}, {transcoder.LaneGPU, true},
		{transcoder.LaneGPU, false}, {transcoder.LaneAudio, true}, {transcoder.LaneAudio, false}, {transcoder.LaneBooks, false},
	} {
		if _, ok := slots.Acquire(c.lane); ok != c.ok {
			t.Fatalf("a %s conversion got a place: %v, want %v", c.lane, ok, c.ok)
		}
	}
}

func TestSlots_GovernPausesOnlyTheLaneOverItsLimit(t *testing.T) {
	slots := fixedSlots(map[transcoder.Lane]int{transcoder.LaneCPU: 1, transcoder.LaneGPU: 1})
	first, second, gpu := &fakeProcess{}, &fakeProcess{}, &fakeProcess{}
	slots.Track(transcoder.LaneCPU, first)
	slots.Track(transcoder.LaneCPU, second)
	slots.Track(transcoder.LaneGPU, gpu)
	slots.Govern()
	if first.Paused() || !second.Paused() || gpu.Paused() {
		t.Errorf("paused = %v %v %v, want only the younger processor conversion", first.Paused(), second.Paused(), gpu.Paused())
	}
}

func TestSlots_FreeCountsTheNodesPlacesApartAndGivesBackWhatTheyCannotHold(t *testing.T) {
	slots := fixedSlots(map[transcoder.Lane]int{transcoder.LaneCPU: 1, transcoder.LaneGPU: 2, transcoder.LaneAudio: 8, transcoder.LaneBooks: 8})
	want := func(step string, cpu, gpu, audio, books, node int) {
		t.Helper()
		lanes := map[transcoder.Lane]int{transcoder.LaneCPU: cpu, transcoder.LaneGPU: gpu, transcoder.LaneAudio: audio, transcoder.LaneBooks: books}
		if got := slots.Free(); !maps.Equal(got.Lanes, lanes) || got.NodeVideo != node {
			t.Errorf("%s: free = %+v, want %v and %d on nodes", step, got, lanes, node)
		}
	}
	slots.Elsewhere = func() map[transcoder.Lane]int {
		return map[transcoder.Lane]int{transcoder.LaneCPU: 1, transcoder.LaneGPU: 1, transcoder.LaneAudio: 3}
	}
	want("with a node", 1, 2, 11, 8, 2)
	slots.Reserve(transcoder.LaneGPU)
	slots.Reserve(transcoder.LaneAudio)
	want("one video and one audio on their way", 1, 2, 10, 8, 1)
	slots.Reserve(transcoder.LaneGPU)
	release := slots.Reserve(transcoder.LaneGPU)
	want("more video than the node holds", 1, 1, 10, 8, 0)
	release()
	release()
	want("one given back", 1, 2, 10, 8, 0)
	slots.Here = func() bool { return false }
	want("converting off here", 0, 0, 2, 8, 0)
}
