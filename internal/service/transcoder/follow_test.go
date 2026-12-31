package transcoder_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/service/transcoder"
)

// A conversion handed to a node is listed from the start: waiting, then under the node's name with what it reports.
func TestRunFile_AConversionOnAnotherNodeIsListed(t *testing.T) {
	p := musicPipeline(t)
	announced := make(chan transcoder.Running, 8)
	p.svc.Live = &transcoder.Live{Announce: func(item transcoder.Running, running bool) {
		if running {
			announced <- item
		}
	}}
	listed := func() transcoder.Running {
		t.Helper()
		all := p.svc.Live.Snapshot()
		if len(all) != 1 {
			t.Fatalf("listed %+v", all)
		}
		return all[0]
	}
	stop := errors.New("stop")
	p.svc.Delegate = func(_ context.Context, conversion transcoder.Conversion) (transcoder.Product, error) {
		if got := listed(); !got.Waiting || got.Node != "" {
			t.Errorf("before a node took it: %+v", got)
		}
		conversion.Taken("Loft", p.svc.Hardware)
		if got := listed(); got.Waiting || got.Node != "Loft" || got.Engine == "" || got.Percent() != 0 {
			t.Errorf("taken: %+v", got)
		}
		<-announced
		<-announced
		conversion.Hooks.Progress.Set(50, 200)
		p.clock.BlockUntilWaiters(1)
		p.clock.Advance(5 * time.Second)
		if got := <-announced; got.OutSeconds != 50 || got.Speed != 10 || got.Node != "Loft" {
			t.Errorf("reported: %+v", got)
		}
		return transcoder.Product{}, stop
	}
	if err := p.svc.RunFile(t.Context(), 1, jobs.NewProgress(p.clock)); err != nil && !errors.Is(err, stop) {
		t.Fatal(err)
	}
	if left := p.svc.Live.Snapshot(); len(left) != 0 {
		t.Errorf("still listed %+v", left)
	}
}
