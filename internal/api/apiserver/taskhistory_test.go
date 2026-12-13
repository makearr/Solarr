package apiserver_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/settings"
)

type fakeTaskHistory struct {
	rows []apiserver.TaskHourRow
	runs []apiserver.TaskRunRow
}

func (f *fakeTaskHistory) Hours(context.Context, time.Time) ([]apiserver.TaskHourRow, error) {
	return f.rows, nil
}

func (f *fakeTaskHistory) Longest(context.Context, time.Time, int) ([]apiserver.TaskRunRow, error) {
	return f.runs, nil
}

func TestGetTaskHistory_AnySignedInPersonSeesTheHours(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.taskHistory.rows = []apiserver.TaskHourRow{{JobType: "library.scan", HourStartUnix: 3600, RunMs: 90_000, Runs: 2}}
	fixture.taskHistory.runs = []apiserver.TaskRunRow{
		{JobType: "library.scan", StartedUnix: 100, DurationSeconds: 600, Outcome: "yielded"},
		{JobType: "library.scan", StartedUnix: 900, DurationSeconds: 60, Outcome: "succeeded"},
		{JobType: "library.scan", StartedUnix: 950, DurationSeconds: 5, Outcome: "retrying"},
	}
	fixture.createUser(t, "listener", settings.RoleReadonly)
	cookies := fixture.signIn(t, "listener")

	recorder := fixture.do(authedGet(t, cookies, "/api/v1/schedules/history"))
	var body struct {
		Hours []struct {
			HourStart int64  `json:"hour_start"`
			JobType   string `json:"job_type"`
			Name      string `json:"name"`
			RunMs     int64  `json:"run_ms"`
			Runs      int64  `json:"runs"`
		} `json:"hours"`
		LongestRuns []struct {
			StartedAt       int64  `json:"started_at"`
			DurationSeconds int64  `json:"duration_seconds"`
			Outcome         string `json:"outcome"`
		} `json:"longest_runs"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); recorder.Code != http.StatusOK || err != nil {
		t.Fatalf("status %d err %v body %s", recorder.Code, err, recorder.Body)
	}
	if len(body.Hours) != 1 || body.Hours[0].HourStart != 3600 || body.Hours[0].JobType != "library.scan" || body.Hours[0].RunMs != 90_000 || body.Hours[0].Runs != 2 || body.Hours[0].Name == "" {
		t.Fatalf("hours = %+v, want the scan row, named", body.Hours)
	}
	var outcomes []string
	for _, run := range body.LongestRuns {
		outcomes = append(outcomes, run.Outcome)
	}
	if len(body.LongestRuns) != 3 || body.LongestRuns[0].DurationSeconds != 600 || !slices.Equal(outcomes, []string{"yielded", "finished", "failed"}) {
		t.Fatalf("longest runs = %+v, want the three runs with yielded, finished and failed outcomes", body.LongestRuns)
	}
	if recorder := fixture.do(authedGet(t, nil, "/api/v1/schedules/history")); recorder.Code != http.StatusUnauthorized {
		t.Fatalf("signed out: status %d, want 401", recorder.Code)
	}
}
