package logbuffer_test

import (
	"context"
	"log/slog"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/platform/logbuffer"
)

func TestRing_GroupsTheSameFaultOverDifferentThings(t *testing.T) {
	ring, logger := newRing(t, 10)
	logger.Info("not a problem")
	logger.Warn("could not read", slog.String("error", `open /music/a/1.flac: "one" timed out after 30s`))
	logger.Error("could not read", slog.String("error", `open /music/b/22.flac: "two" timed out after 5s`))
	logger.Warn("could not read", slog.String("error", `open /music/c/3.flac: permission denied`))
	logger.Warn("could not write", slog.String("error", `open /music/a/1.flac: permission denied`))

	problems := ring.Problems()
	if len(problems) != 3 {
		t.Fatalf("problems = %+v", problems)
	}
	var grouped logbuffer.Problem
	for _, each := range problems {
		if each.Count == 2 {
			grouped = each
		}
	}
	if grouped.Level != "ERROR" || grouped.Shape != "open <path>: <text> timed out after <n>s" {
		t.Errorf("grouped = %+v", grouped)
	}
	if !slices.Contains(grouped.Latest.Attrs, `error=open /music/b/22.flac: "two" timed out after 5s`) || slices.Equal(grouped.First.Attrs, grouped.Latest.Attrs) {
		t.Errorf("first %v latest %v", grouped.First.Attrs, grouped.Latest.Attrs)
	}
}

func TestRing_AReviewedProblemComesBackWhenItRecurs(t *testing.T) {
	ring, logger := newRing(t, 10)
	logger.Warn("x")
	id := ring.Problems()[0].ID
	if ring.Review("nothing") || !ring.Review(id) || !ring.Problems()[0].Reviewed {
		t.Fatal("review")
	}
	logger.Warn("x")
	if got := ring.Problems()[0]; got.Reviewed || got.Count != 2 {
		t.Errorf("after recurring = %+v", got)
	}
}

func TestRing_KeepsABoundedNumberOfProblems(t *testing.T) {
	ring, logger := newRing(t, 10)
	for i := range 201 {
		logger.Warn("fault " + string(rune('a'+i%26)) + string(rune('a'+i/26)))
	}
	if got := len(ring.Problems()); got != 200 {
		t.Errorf("problems = %d", got)
	}
}

func TestWith_EveryLineOfTheContextCarriesTheID(t *testing.T) {
	ring, logger := newRing(t, 10)
	ctx := logbuffer.With(logbuffer.With(context.Background(), slog.Int64("job_id", 1)), slog.String("request_id", "r"))
	logger.InfoContext(ctx, "carried")
	logger.InfoContext(logbuffer.With(context.Background(), slog.Int64("job_id", 12)), "other")
	logger.Info("plain")

	got := ring.Records(logbuffer.Filter{Attr: "job_id=1"})
	if len(got) != 1 || got[0].Message != "carried" || !slices.Equal(got[0].Attrs, []string{"job_id=1", "request_id=r"}) {
		t.Errorf("job_id=1 = %+v", got)
	}
}
