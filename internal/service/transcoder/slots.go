package transcoder

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/transcode"
)

// governEvery is how often the lane limits are compared with what runs.
const governEvery = 5 * time.Second

// Slots bounds how many conversions run per lane; the limits are read on every call so a settings change applies at once.
type Slots struct {
	limits func(playing bool) map[Lane]int
	active func() int
	clock  clock.Clock

	// Elsewhere is what worker nodes take beside this machine, per lane; nil is none. The governor ignores it.
	Elsewhere func() map[Lane]int
	// Here says whether this machine converts at all; nil is yes. Books are always made here.
	Here func() bool

	mu       sync.Mutex
	acquired map[Lane]int
	// reserved are conversions on their way to a node.
	reserved map[Lane]int
	// tracked is in the order the processes started.
	tracked []*trackedProcess
}

type trackedProcess struct {
	lane    Lane
	process transcode.Process
}

// NewSlots builds it; limits answers the lane limits for normal use or while a viewer is converting, and active how many viewers are.
func NewSlots(limits func(playing bool) map[Lane]int, active func() int, cl clock.Clock) *Slots {
	return &Slots{limits: limits, active: active, clock: cl, acquired: map[Lane]int{}, reserved: map[Lane]int{}}
}

func (s *Slots) limitsNow() map[Lane]int { return s.limits(s.active() > 0) }

// Reserve counts a conversion that is on its way to a node as taking a place in the lane until released.
func (s *Slots) Reserve(lane Lane) (release func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reserved[lane]++
	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.reserved[lane]--
		})
	}
}

// Acquire takes one of this machine's places in the lane; false when it is full. The release gives it back.
func (s *Slots) Acquire(lane Lane) (release func(), ok bool) {
	limits := s.limitsNow()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.acquired[lane] >= limits[lane] {
		return nil, false
	}
	s.acquired[lane]++
	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.acquired[lane]--
		})
	}, true
}

// Places are how many more files may start: in each lane, and video of either lane on the worker nodes, which encode it
// with what they have, whatever lane this machine would take.
type Places struct {
	Lanes     map[Lane]int
	NodeVideo int
}

func isVideo(lane Lane) bool { return lane == LaneCPU || lane == LaneGPU }

// Room is how many more files of the lane may start.
func (p Places) Room(lane Lane) int {
	room := max(0, p.Lanes[lane])
	if isVideo(lane) {
		room += p.NodeVideo
	}
	return room
}

// Take uses a place for a file of the lane, its own lane's before one either video lane could use.
func (p *Places) Take(lane Lane) {
	if p.Lanes[lane] <= 0 && isVideo(lane) {
		p.NodeVideo--
		return
	}
	p.Lanes[lane]--
}

// Free is how many more files may start.
func (s *Slots) Free() Places {
	limits := s.limitsNow()
	if s.Here != nil && !s.Here() {
		limits = map[Lane]int{LaneBooks: limits[LaneBooks]}
	}
	var elsewhere map[Lane]int
	if s.Elsewhere != nil {
		elsewhere = s.Elsewhere()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	places := Places{Lanes: map[Lane]int{}}
	for _, lane := range LaneOrder {
		places.Lanes[lane] = limits[lane] - s.acquired[lane]
		if !isVideo(lane) {
			places.Lanes[lane] += elsewhere[lane] - s.reserved[lane]
		}
	}
	// Video on its way takes the nodes' places first; what they cannot hold will come back to its own lane here.
	places.NodeVideo = elsewhere[LaneCPU] + elsewhere[LaneGPU]
	for _, lane := range []Lane{LaneCPU, LaneGPU} {
		taken := min(places.NodeVideo, s.reserved[lane])
		places.NodeVideo -= taken
		places.Lanes[lane] -= s.reserved[lane] - taken
	}
	for lane, count := range places.Lanes {
		places.Lanes[lane] = max(0, count)
	}
	return places
}

// Track lets the governor pause and resume a running process; the returned function forgets it.
func (s *Slots) Track(lane Lane, process transcode.Process) (untrack func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry := &trackedProcess{lane: lane, process: process}
	s.tracked = append(s.tracked, entry)
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		for i, other := range s.tracked {
			if other == entry {
				s.tracked = append(s.tracked[:i], s.tracked[i+1:]...)
				return
			}
		}
	}
}

// Govern pauses the youngest processes of a lane over its limit and resumes the oldest paused ones that fit again.
func (s *Slots) Govern() {
	limits := s.limitsNow()
	s.mu.Lock()
	tracked := slices.Clone(s.tracked)
	s.mu.Unlock()
	running := map[Lane][]*trackedProcess{}
	var paused []*trackedProcess
	// Oldest first, as they were tracked.
	for _, entry := range tracked {
		if entry.process.Paused() {
			paused = append(paused, entry)
		} else {
			running[entry.lane] = append(running[entry.lane], entry)
		}
	}
	for lane, processes := range running {
		for len(processes) > max(0, limits[lane]) {
			last := len(processes) - 1
			_ = processes[last].process.Pause() // a process that just ended cannot be paused, and needs no pause
			processes = processes[:last]
		}
		running[lane] = processes
	}
	for _, entry := range paused {
		if len(running[entry.lane]) < limits[entry.lane] {
			_ = entry.process.Resume()
			running[entry.lane] = append(running[entry.lane], entry)
		}
	}
}

// Run governs until the context ends.
func (s *Slots) Run(ctx context.Context) {
	ticker := s.clock.NewTicker(governEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C():
			s.Govern()
		}
	}
}
