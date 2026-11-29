package statistics_test

import (
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/statistics"
)

func TestActivityBetween_CountsOnlyTheSpan(t *testing.T) {
	opened := openStatistics(t)
	history := statistics.NewHistory(opened)
	at := time.Unix(10_000, 0)
	for _, entry := range []statistics.HistoryEntry{
		{At: at.Unix(), Kind: "download.grabbed"}, {At: at.Unix() + 5, Kind: "download.grabbed"},
		{At: at.Unix() + 6, Kind: "download.imported"}, {At: at.Unix() + 60, Kind: "download.failed"},
	} {
		if _, err := history.Append(t.Context(), entry); err != nil {
			t.Fatal(err)
		}
	}
	got, err := statistics.ActivityBetween(t.Context(), opened, at, at.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if want := (statistics.Activity{Grabbed: 2, Imported: 1}); got != want {
		t.Errorf("activity = %+v, want %+v (the failure falls in the next minute)", got, want)
	}
}
