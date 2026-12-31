package transcoder

import (
	"sort"
	"sync"
	"time"
)

// Running is one conversion in progress as ffmpeg's progress pipe last said: kept in memory, never written to a database.
type Running struct {
	MediaObjectID, CategoryID int64
	Path, Kind, Engine        string
	Pass                      int
	// OutSeconds is how much of the file is converted, TotalSeconds how long it is (0 when unknown).
	OutSeconds, TotalSeconds float64
	// Speed is how many seconds of the file are converted per second, as ffmpeg measures it.
	Speed     float64
	StartedAt time.Time
	// Node is the other machine converting it, empty when this one does; Waiting while no node has taken it.
	Node    string
	Waiting bool
}

// Percent is how much is done, 0 to 100; 0 when the length is unknown.
func (r Running) Percent() float64 {
	if r.TotalSeconds <= 0 {
		return 0
	}
	return min(100, 100*r.OutSeconds/r.TotalSeconds)
}

// Remaining is how long is left at the current speed; 0 when it cannot be said.
func (r Running) Remaining() time.Duration {
	if r.Speed <= 0 || r.TotalSeconds <= r.OutSeconds {
		return 0
	}
	return time.Duration((r.TotalSeconds - r.OutSeconds) / r.Speed * float64(time.Second))
}

// publishEvery is the least time between two announcements of one conversion's progress.
const publishEvery = 2 * time.Second

// Live keeps the running conversions. Announce, when set, is told of a change (running false when it ended); calls to
// it are at most one per conversion per publishEvery.
type Live struct {
	Announce func(item Running, running bool)

	mu        sync.Mutex
	items     map[int64]Running
	announced map[int64]time.Time
}

// Begin notes a conversion started, or started again by another pass or engine.
func (l *Live) Begin(item Running, now time.Time) {
	if l == nil {
		return
	}
	l.mu.Lock()
	if l.items == nil {
		l.items, l.announced = map[int64]Running{}, map[int64]time.Time{}
	}
	l.items[item.MediaObjectID] = item
	l.announced[item.MediaObjectID] = now
	l.mu.Unlock()
	if l.Announce != nil {
		l.Announce(item, true)
	}
}

// Taken records which machine took a waiting conversion.
func (l *Live) Taken(id int64, node, engine string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	item, found := l.items[id]
	if !found {
		l.mu.Unlock()
		return
	}
	item.Node, item.Waiting = node, false
	if engine != "" {
		item.Engine = engine
	}
	l.items[id] = item
	l.mu.Unlock()
	if l.Announce != nil {
		l.Announce(item, true)
	}
}

// Update records what ffmpeg reported.
func (l *Live) Update(id int64, outSeconds, speed float64, now time.Time) {
	if l == nil {
		return
	}
	l.mu.Lock()
	item, found := l.items[id]
	if !found {
		l.mu.Unlock()
		return
	}
	item.OutSeconds = outSeconds
	if speed > 0 {
		item.Speed = speed
	}
	l.items[id] = item
	due := now.Sub(l.announced[id]) >= publishEvery
	if due {
		l.announced[id] = now
	}
	l.mu.Unlock()
	if due && l.Announce != nil {
		l.Announce(item, true)
	}
}

// End notes the conversion over.
func (l *Live) End(id int64) {
	if l == nil {
		return
	}
	l.mu.Lock()
	item, found := l.items[id]
	delete(l.items, id)
	delete(l.announced, id)
	l.mu.Unlock()
	if found && l.Announce != nil {
		l.Announce(item, false)
	}
}

// Snapshot lists the running conversions, the longest running first.
func (l *Live) Snapshot() []Running {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	out := make([]Running, 0, len(l.items))
	for _, item := range l.items {
		out = append(out, item)
	}
	l.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		if !out[i].StartedAt.Equal(out[j].StartedAt) {
			return out[i].StartedAt.Before(out[j].StartedAt)
		}
		return out[i].MediaObjectID < out[j].MediaObjectID
	})
	return out
}
