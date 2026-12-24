package jobs_test

import (
	"context"
	"io"
	"log/slog"
	"strconv"
	"testing"

	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/platform/logbuffer"
)

func TestExecute_AHandlersLinesCarryTheJobID(t *testing.T) {
	queue, fake := newQueue(t)
	executor := newExecutor(t, queue, fake, jobs.ModeNormal)
	ring := logbuffer.NewRing(slog.NewTextHandler(io.Discard, nil), 10)
	logger := slog.New(ring)
	executor.Handle(typeBackup, jobs.HandlerFunc(func(ctx context.Context, _ jobs.Job) error {
		logger.InfoContext(ctx, "inside")
		return nil
	}))
	enqueued := mustEnqueue(t, queue, jobs.Request{Type: typeBackup})
	executor.Execute(t.Context(), claimOne(t, queue, jobs.PoolMaintenance, "worker-1"))

	if got := ring.Records(logbuffer.Filter{Attr: "job_id=" + strconv.FormatInt(enqueued.ID, 10)}); len(got) != 1 {
		t.Errorf("lines = %+v", got)
	}
}
