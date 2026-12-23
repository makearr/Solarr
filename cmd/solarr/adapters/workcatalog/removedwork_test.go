package workcatalog_test

import (
	"context"
	"strconv"
	"testing"

	"github.com/makearr/Solarr/cmd/solarr/adapters/adaptertest"
	"github.com/makearr/Solarr/cmd/solarr/adapters/workcatalog"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/platform/clock"
)

func TestRemovedWorkJob_OnlyARemovedWorkIsDone(t *testing.T) {
	opened := adaptertest.NewLibrary(t)
	result, err := library.NewSeries(opened).Upsert(t.Context(), clock.NewFakeAtEpoch().Now(), library.SeriesWrite{
		Work: library.WorkIdentity{MediaType: "tv", CanonicalTitle: "Lantern Bay", SortTitle: "Lantern Bay"},
		IDs:  []library.ExternalIDWrite{{Provider: "tvdb", ExternalID: "lantern"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	removed := workcatalog.RemovedWorkJob(opened)
	job := func(payload string) jobs.Job { return jobs.Job{Payload: []byte(payload)} }
	present := job(`{"work_id":` + strconv.FormatInt(result.WorkID, 10) + `}`)
	gone := job(`{"work_id":` + strconv.FormatInt(result.WorkID+1000, 10) + `}`)
	for name, check := range map[string]struct {
		job  jobs.Job
		want bool
	}{"present": {present, false}, "removed": {gone, true}, "no work": {job(`{"root":1}`), false}, "not json": {job(`x`), false}} {
		if got := removed(t.Context(), check.job); got != check.want {
			t.Errorf("%s: removed = %v, want %v", name, got, check.want)
		}
	}
	broken, cancel := context.WithCancel(t.Context())
	cancel()
	if removed(broken, gone) {
		t.Error("a database that cannot be read says the work is removed")
	}
}
