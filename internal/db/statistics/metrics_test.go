package statistics_test

import (
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/statistics"
	"github.com/makearr/Solarr/internal/db/statistics/statisticstest"
)

func TestMetrics_RollUpKeepsAveragesAndPrunesMinutes(t *testing.T) {
	metrics := statistics.NewMetrics(statisticstest.Open(t))
	ctx := t.Context()
	base := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	for i, value := range []float64{10, 20, 30} {
		err := metrics.Record(ctx, base.Add(time.Duration(i)*time.Minute), []statistics.MetricSample{{Series: "process.cpu", Value: value}})
		if err != nil {
			t.Fatal(err)
		}
	}
	now := base.Add(3 * time.Hour)
	if err := metrics.Maintain(ctx, now); err != nil {
		t.Fatal(err)
	}
	minutes, resolution, err := metrics.Range(ctx, "process.cpu", "", base, now)
	if err != nil || resolution != 60 || len(minutes) != 3 {
		t.Fatalf("minutes = %v resolution %d err %v", minutes, resolution, err)
	}
	later := base.Add(72 * time.Hour)
	if err := metrics.Maintain(ctx, later); err != nil {
		t.Fatal(err)
	}
	hours, resolution, err := metrics.Range(ctx, "process.cpu", "", base, later)
	if err != nil || resolution != 3600 {
		t.Fatalf("resolution %d err %v", resolution, err)
	}
	if len(hours) != 1 || hours[0].Value != 20 || !hours[0].At.Equal(base) {
		t.Fatalf("hours = %+v", hours)
	}
	scopes, err := metrics.Scopes(ctx)
	if err != nil || len(scopes) != 1 || scopes[0].Series != "process.cpu" {
		t.Fatalf("scopes = %v %v", scopes, err)
	}
}

func TestMetrics_MaintainRollsEveryFinishedHourAndPrunesWindowByWindow(t *testing.T) {
	metrics := statistics.NewMetrics(statisticstest.Open(t))
	ctx := t.Context()
	if err := metrics.Maintain(ctx, time.Date(2026, 11, 5, 0, 0, 0, 0, time.UTC)); err != nil {
		t.Fatalf("Maintain on an empty table: %v", err)
	}
	base := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	// Minutes of ten hours, the first three older than the 48 h the minutes are kept.
	for hour := range 10 {
		for _, value := range []float64{10, 30} {
			at := base.Add(time.Duration(hour)*time.Hour + time.Duration(value)*time.Minute)
			if err := metrics.Record(ctx, at, []statistics.MetricSample{{Series: "process.cpu", Value: value}}); err != nil {
				t.Fatal(err)
			}
		}
	}
	now := base.Add(48*time.Hour + 5*time.Hour + 30*time.Minute)
	if err := metrics.Maintain(ctx, now); err != nil {
		t.Fatal(err)
	}
	hours, _, err := metrics.Range(ctx, "process.cpu", "", base, base.Add(100*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	var rolled []int
	for _, point := range hours {
		if point.Value != 20 {
			t.Errorf("hour %v = %v, want the average 20", point.At, point.Value)
		}
		rolled = append(rolled, int(point.At.Sub(base)/time.Hour))
	}
	// Rolled hours are the ones of the last 48 h before the current hour; the older minutes were pruned unrolled.
	if want := []int{5, 6, 7, 8, 9}; len(rolled) != len(want) {
		t.Fatalf("rolled hours = %v, want %v", rolled, want)
	}
}
