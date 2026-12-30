package procstat

import (
	"testing"
	"time"
)

func TestHistory_KeepsTheRecentPointsOfEachMachine(t *testing.T) {
	var history History
	start := time.Unix(1_000_000, 0)
	for i := range historyPoints + 5 {
		history.Add(0, Point{At: start.Add(time.Duration(i) * time.Second), ResidentBytes: int64(i)})
	}
	history.Add(3, Point{At: start, ResidentBytes: 7})

	got := history.Points(0, start.Add(3*time.Minute))
	if len(got) != historyPoints || got[0].ResidentBytes != 5 || got[len(got)-1].ResidentBytes != historyPoints+4 {
		t.Fatalf("Points(0) = %d points from %d to %d", len(got), got[0].ResidentBytes, got[len(got)-1].ResidentBytes)
	}
	if other := history.Points(3, start); len(other) != 1 || other[0].ResidentBytes != 7 {
		t.Errorf("Points(3) = %+v", other)
	}
	if old := history.Points(3, start.Add(historyFor+time.Second)); old != nil {
		t.Errorf("Points(3) long after = %+v, want none", old)
	}
}
