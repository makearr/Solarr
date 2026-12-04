package transcoder_test

import (
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/transcode"
	"github.com/makearr/Solarr/internal/service/transcoder"
)

func TestLive_KeepsTheLatestProgressAnnouncesAtMostEveryTwoSecondsAndForgetsAnEndedRun(t *testing.T) {
	fake := clock.NewFakeAtEpoch()
	var announced []float64
	var ended int
	live := &transcoder.Live{Announce: func(item transcoder.Running, running bool) {
		if running {
			announced = append(announced, item.OutSeconds)
		} else {
			ended++
		}
	}}
	live.Begin(transcoder.Running{MediaObjectID: 5, Engine: "qsv", TotalSeconds: 100, StartedAt: fake.Now()}, fake.Now())
	live.Update(5, 10, 2, fake.Now()) // too soon after the start
	fake.Advance(2 * time.Second)
	live.Update(5, 20, 2, fake.Now()) // announced
	fake.Advance(time.Second)
	live.Update(5, 30, 0, fake.Now()) // held back, and a zero speed keeps the last one
	snapshot := live.Snapshot()
	if len(snapshot) != 1 || snapshot[0].OutSeconds != 30 || snapshot[0].Speed != 2 || snapshot[0].Percent() != 30 || snapshot[0].Remaining() != 35*time.Second {
		t.Fatalf("snapshot = %+v, want 30 s done at speed 2: 30 %% with 35 s left", snapshot)
	}
	if len(announced) != 2 || announced[1] != 20 {
		t.Errorf("announced %v, want the start and one update, nothing in between", announced)
	}
	live.End(5)
	if len(live.Snapshot()) != 0 || ended != 1 {
		t.Errorf("after the end: %d running, %d end announcements; want none and one", len(live.Snapshot()), ended)
	}
	var none *transcoder.Live
	none.Begin(transcoder.Running{}, fake.Now())
	none.Update(1, 1, 1, fake.Now())
	none.End(1)
	if none.Snapshot() != nil {
		t.Error("a nil Live must answer nothing")
	}
}

func TestRunFile_ShowsTheConversionWhileItRunsWithItsEnginePassAndSpeed(t *testing.T) {
	p := musicPipeline(t)
	var seen []transcoder.Running
	p.svc.Live = &transcoder.Live{}
	p.starter.Next = func(args []string) transcode.FakeRun {
		out := args[len(args)-1]
		seen = p.svc.Live.Snapshot()
		p.writeFile(t, out, 800_000)
		p.prober.set(out, m4aResult(800_000))
		return transcode.FakeRun{Reports: []transcode.Progress{{OutTime: 100 * time.Second, Speed: 12.5}}}
	}
	if err := p.run(t, 1); err != nil {
		t.Fatal(err)
	}
	if len(seen) != 1 || seen[0].MediaObjectID != 1 || seen[0].Engine != "software" || seen[0].Kind != "audio" || seen[0].TotalSeconds != trackSeconds || seen[0].Path != "Album/t1.flac" {
		t.Errorf("running while the encode started = %+v, want the one file with its engine, kind, length and path", seen)
	}
	if left := p.svc.Live.Snapshot(); len(left) != 0 || p.item(1).State != library.TranscodeDone {
		t.Errorf("after the run: %d still listed, state %s; want none and done", len(left), p.item(1).State)
	}
}
