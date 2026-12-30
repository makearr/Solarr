package procstat

import (
	"slices"
	"sync"
	"time"
)

const (
	// historyPoints is how much of the recent past is kept per machine; nothing is written down.
	historyPoints = 120
	// historyFor drops a machine's points once they stop saying anything about now.
	historyFor = 10 * time.Minute
)

// Point is what one Solarr process used at one moment.
type Point struct {
	At                                        time.Time
	CPUPercent                                float64 // of one core
	ResidentBytes                             int64
	DiskReadBytesPerSec, DiskWriteBytesPerSec float64
}

// History holds the recent points of this process (0) and of each node, by node id.
type History struct {
	mu     sync.Mutex
	points map[int64][]Point
}

// Add appends a point for a machine, dropping the oldest beyond the kept number.
func (h *History) Add(machine int64, point Point) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.points == nil {
		h.points = map[int64][]Point{}
	}
	h.points[machine] = append(h.points[machine], point)
	h.points[machine] = h.points[machine][max(0, len(h.points[machine])-historyPoints):]
}

// Points answers a machine's points still recent at now, oldest first.
func (h *History) Points(machine int64, now time.Time) []Point {
	h.mu.Lock()
	defer h.mu.Unlock()
	kept := h.points[machine]
	from := slices.IndexFunc(kept, func(point Point) bool { return now.Sub(point.At) <= historyFor })
	if from < 0 {
		return nil
	}
	return slices.Clone(kept[from:])
}
