package transcoder_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/nodes"
	"github.com/makearr/Solarr/internal/nodes/delegate"
	"github.com/makearr/Solarr/internal/platform/transcode"
	"github.com/makearr/Solarr/internal/service/transcoder"
)

type converting struct {
	kinds []nodes.Kind
	gone  bool
}

func (c *converting) Run(ctx context.Context, errand nodes.Errand) error {
	c.kinds = append(c.kinds, errand.Kind)
	if c.gone {
		return nodes.ErrLost
	}
	return errand.Run(ctx)
}

// throughBroker sends the pipeline's conversions through a broker whose built-in node takes the given groups.
func (p *pipeline) throughBroker(node *converting, groups ...nodes.Group) {
	on := map[nodes.Group]bool{}
	for _, group := range groups {
		on[group] = true
	}
	broker := nodes.NewBroker(func() []nodes.NodeState {
		return []nodes.NodeState{{ID: 1, Builtin: true, Online: true, Enabled: true, Groups: on}}
	}, func(int64) nodes.Runner { return node })
	seam := delegate.Seam{Broker: func() *nodes.Broker { return broker }, Roots: func() map[int64]string { return map[int64]string{1: "/lib"} },
		Hardware: func(int64) transcoder.Hardware { return p.svc.Hardware }}
	p.svc.Delegate = func(ctx context.Context, conversion transcoder.Conversion) (transcoder.Product, error) {
		return seam.Convert(ctx, conversion.Order.MediaObjectID, conversion, nil, p.svc.Convert)
	}
}

// G5: a conversion through the broker records what a direct one does, a second pass and a refusal included.
func TestRunFile_ThroughTheBrokerRecordsTheSame(t *testing.T) {
	for name, sizes := range map[string][]int{"accepted": {800_000}, "second pass": {4_000_000, 800_000}, "refused": {4_000_000}} {
		record := func(through bool) string {
			p := musicPipeline(t)
			p.outputs(t, sizes, m4aResult)
			node := &converting{}
			if through {
				p.throughBroker(node, nodes.GroupTranscode)
			}
			if err := p.run(t, 1); err != nil {
				t.Fatal(err)
			}
			if through != (len(node.kinds) == 1) {
				t.Errorf("%s: errands = %v", name, node.kinds)
			}
			return fmt.Sprintf("%+v\n%+v\n%+v\n%d passes started", p.item(1), p.reported.done, p.items.replaced, len(p.starter.Started()))
		}
		if direct, brokered := record(false), record(true); direct != brokered {
			t.Errorf("%s through the broker:\n%s\ndirect:\n%s", name, brokered, direct)
		}
	}
}

func TestRunFile_WithNoNodeToConvertTheFileWaits(t *testing.T) {
	p := musicPipeline(t)
	p.outputs(t, []int{800_000}, m4aResult)
	p.throughBroker(&converting{})
	if err := p.run(t, 1); err != nil {
		t.Fatal(err)
	}
	if item := p.item(1); item.State != library.TranscodeNeeded || item.Attempts != 0 || len(p.starter.Started()) != 0 {
		t.Errorf("item = %+v after %d starts, want it waiting with no attempt counted", item, len(p.starter.Started()))
	}
}

// A conversion safe mode or a read-only mode holds back issues no errand, so no node changes a file.
func TestRunFile_AHeldBackConversionIssuesNoErrand(t *testing.T) {
	for name, hold := range map[string]func(*pipeline){
		"safe mode":      func(p *pipeline) { p.svc.SafeMode = true },
		"read-only mode": func(p *pipeline) { p.svc.HeldReason = func() string { return "read_only_mode" } },
	} {
		p := musicPipeline(t)
		p.outputs(t, []int{800_000}, m4aResult)
		node := &converting{}
		p.throughBroker(node, nodes.GroupTranscode)
		hold(p)
		if err := p.run(t, 1); err != nil {
			t.Fatal(err)
		}
		if len(node.kinds) != 0 || len(p.starter.Started()) != 0 {
			t.Errorf("%s: errands %v, %d conversions started", name, node.kinds, len(p.starter.Started()))
		}
	}
}

func TestRunFile_ALostNodeSpendsAnAttemptOnlyWhenItHappensTwiceInARow(t *testing.T) {
	p := musicPipeline(t)
	p.throughBroker(&converting{gone: true}, nodes.GroupTranscode)
	for run, want := range []struct {
		attempts    int64
		interrupted bool
	}{{0, true}, {1, false}, {1, true}} {
		if run > 0 {
			_ = p.items.Transition(context.Background(), 1, library.TranscodeNeeded, library.TranscodeRunning, nil)
		}
		if err := p.run(t, 1); err != nil {
			t.Fatal(err)
		}
		if item := p.item(1); item.State != library.TranscodeNeeded || item.Attempts != want.attempts || item.Interrupted != want.interrupted {
			t.Errorf("run %d: item = %+v, want needed with %+v", run+1, item, want)
		}
	}
}

// The place a machine gives decides the engine: a GPU with no places leaves the file to the processor.
func TestRunFile_TheLaneGivenDecidesTheEngine(t *testing.T) {
	for name, c := range map[string]struct {
		lanes  map[string]int
		engine string
	}{"a GPU place": {map[string]int{"cpu": 0, "gpu": 1}, "qsv"}, "only processor places": {map[string]int{"cpu": 1, "gpu": 0}, "software"}} {
		p := gpuFilm(t, true)
		scriptedStarts(t, p, func(out string) transcode.FakeRun {
			p.writeFile(t, out, 4_000_000)
			p.prober.set(out, mp4Result(4_000_000))
			return transcode.FakeRun{Reports: []transcode.Progress{{OutTime: 20 * time.Second}}}
		})
		broker := nodes.NewBroker(func() []nodes.NodeState {
			return []nodes.NodeState{{ID: 7, Online: true, Enabled: true, Groups: map[nodes.Group]bool{nodes.GroupTranscode: true},
				Roots: map[int64]nodes.RootAccess{1: {Mapped: true, Writable: true}}, Lanes: c.lanes}}
		}, func(int64) nodes.Runner { return &converting{} })
		seam := delegate.Seam{Broker: func() *nodes.Broker { return broker }, Roots: func() map[int64]string { return map[int64]string{1: "/lib"} },
			Hardware: func(int64) transcoder.Hardware { return p.svc.Hardware }}
		p.svc.Delegate = func(ctx context.Context, conversion transcoder.Conversion) (transcoder.Product, error) {
			return seam.Convert(ctx, conversion.Order.MediaObjectID, conversion, nil, p.svc.Convert)
		}
		if err := p.run(t, 1); err != nil {
			t.Fatal(err)
		}
		if item := p.item(1); item.State != library.TranscodeDone || item.Engine != c.engine || len(p.starter.Started()) != 1 {
			t.Errorf("%s: item = %+v after %d starts, want done by %s at once", name, item, len(p.starter.Started()), c.engine)
		}
	}
}
