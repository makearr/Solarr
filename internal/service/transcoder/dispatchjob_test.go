package transcoder_test

import (
	"context"
	"errors"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/transcode"
	"github.com/makearr/Solarr/internal/service/transcoder"
)

func needed(p *pipeline, id int64, rel string, interrupted bool) {
	p.items.items[id] = &library.TranscodeItem{MediaObjectID: id, CategoryID: 3, Kind: "audio", State: library.TranscodeNeeded, Lane: "audio", Interrupted: interrupted}
	p.items.paths[id] = []library.ObjectPath{{RootFolderID: 7, RelPath: rel}}
}

func analysisJobs(q *queuedJobs) []string {
	var keys []string
	for _, request := range q.requests {
		if request.Type == "transcode.analyze" {
			keys = append(keys, request.ActionKey)
		}
	}
	return keys
}

func fileJobs(q *queuedJobs) []string {
	var keys []string
	for _, request := range q.requests {
		if request.Type == "transcode.file" {
			keys = append(keys, request.ActionKey)
		}
	}
	return keys
}

func TestDispatch_StartsTheWaitingFilesInOrderAndQueuesTheAnalysis(t *testing.T) {
	p := newPipeline(t, musicTarget(), nil)
	needed(p, 1, "a/1.flac", false)
	needed(p, 2, "b/2.flac", true)
	needed(p, 3, "c/3.flac", false)
	if err := p.svc.Dispatch(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := fileJobs(p.queue)
	want := []string{"transcode:2", "transcode:1", "transcode:3"}
	if len(got) != 3 || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Errorf("file jobs = %v, want the interrupted file first, then by path: %v", got, want)
	}
	for id := int64(1); id <= 3; id++ {
		if item := p.item(id); item.State != library.TranscodeRunning || item.LastRunSeq == 0 {
			t.Errorf("item %d = %+v, want running with a run number", id, item)
		}
	}
	analyses := 0
	for _, request := range p.queue.requests {
		if request.Type == "transcode.analyze" && request.ActionKey == "transcode.analyze:"+strconv.Itoa(3) {
			analyses++
		}
	}
	if analyses != 1 {
		t.Errorf("analyses queued = %d, want 1", analyses)
	}
}

func TestDispatch_AStartedFileShowsNoErrorOfItsEarlierRun(t *testing.T) {
	p := newPipeline(t, musicTarget(), nil)
	needed(p, 1, "a/1.flac", false)
	p.items.items[1].LastError, p.items.items[1].FailureCode = "result_above_range", "result_above_range"
	if err := p.svc.Dispatch(context.Background()); err != nil {
		t.Fatal(err)
	}
	if item := p.item(1); item.State != library.TranscodeRunning || item.LastError != "" || item.FailureCode != "" {
		t.Errorf("item = %+v, want running with the old error cleared", item)
	}
}

func TestDispatch_TheMasterSwitchOffQueuesNothing(t *testing.T) {
	p := newPipeline(t, musicTarget(), nil)
	needed(p, 1, "a/1.flac", false)
	p.settings.global.Enabled = false
	if err := p.svc.Dispatch(context.Background()); err != nil || len(fileJobs(p.queue)) != 0 || p.item(1).State != library.TranscodeNeeded {
		t.Errorf("err %v, file jobs %v, state %s; want nothing started", err, fileJobs(p.queue), p.item(1).State)
	}
	if analyses := analysisJobs(p.queue); len(analyses) != 1 {
		t.Errorf("analysis jobs = %v, want the library judged although the master switch is off", analyses)
	}
}

func TestDispatch_AKindInBackoffWaitsAndThenProbesWithOneFileFarAway(t *testing.T) {
	p := newPipeline(t, musicTarget(), nil)
	needed(p, 1, "a/1.flac", false)
	needed(p, 2, "z/2.flac", false)
	needed(p, 3, "m/3.flac", false)
	until := p.clock.Now().Add(time.Hour)
	_ = p.items.SaveHealth(context.Background(), library.TranscodeHealth{Kind: "audio", Mode: "backoff", BackoffUntil: until.Unix(), LastFailedID: 1})
	if err := p.svc.Dispatch(context.Background()); err != nil || len(fileJobs(p.queue)) != 0 {
		t.Fatalf("err %v, file jobs %v; want none during the backoff", err, fileJobs(p.queue))
	}
	p.clock.Advance(2 * time.Hour)
	if err := p.svc.Dispatch(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := fileJobs(p.queue); len(got) != 1 || got[0] != "transcode:2" {
		t.Errorf("file jobs = %v, want one probe from the far end, away from the failed file's folder", got)
	}
}

func TestDispatch_SafeModeQueuesNothingWithTheMasterSwitchOn(t *testing.T) {
	p := newPipeline(t, musicTarget(), nil)
	needed(p, 1, "a/1.flac", false)
	p.svc.SafeMode = true
	if err := p.svc.Dispatch(context.Background()); err != nil || len(fileJobs(p.queue)) != 0 || p.item(1).State != library.TranscodeNeeded {
		t.Errorf("err %v, file jobs %v, state %s; want nothing started", err, fileJobs(p.queue), p.item(1).State)
	}
}

func TestDispatch_AReadOnlyModeStartsNothingAndTheQueueResumesWhenItEnds(t *testing.T) {
	p := newPipeline(t, musicTarget(), nil)
	needed(p, 1, "a/1.flac", false)
	held := "read_only_mode"
	p.svc.HeldReason = func() string { return held }
	if err := p.svc.Dispatch(context.Background()); err != nil || len(fileJobs(p.queue)) != 0 || p.item(1).State != library.TranscodeNeeded {
		t.Fatalf("err %v, file jobs %v; want nothing started while held", err, fileJobs(p.queue))
	}
	held = ""
	if err := p.svc.Dispatch(context.Background()); err != nil || len(fileJobs(p.queue)) != 1 {
		t.Errorf("err %v, file jobs %v; want the file started once the mode ended", err, fileJobs(p.queue))
	}
}

// A window of candidates that cannot run (no slot in their lane) must not hide a runnable file behind it.
func TestDispatch_ABlockedPrefixDoesNotHideARunnableFile(t *testing.T) {
	p := newPipeline(t, musicTarget(), nil)
	for id := int64(1); id <= 25; id++ {
		needed(p, id, "a/"+strconv.FormatInt(100+id, 10)+".flac", false)
		p.items.items[id].Lane = "nolane"
	}
	needed(p, 26, "z/last.flac", false)
	if err := p.svc.Dispatch(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := fileJobs(p.queue); len(got) != 1 || got[0] != "transcode:26" {
		t.Errorf("file jobs = %v, want only the runnable file 26 behind the 25 that cannot run", got)
	}
}

func TestUpNext_ListsMoreFilesThanTheLanesHaveRoomForInTheDispatchersOrderAndStartsNothing(t *testing.T) {
	p := newPipeline(t, musicTarget(), nil)
	for id := int64(1); id <= 6; id++ {
		needed(p, id, "dir/"+strconv.Itoa(int(10-id))+".flac", id == 5)
	}
	got, err := p.svc.UpNext(context.Background(), 0, "", 20)
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for _, pick := range got {
		ids = append(ids, pick.Candidate.MediaObjectID)
	}
	if want := []int64{5, 6, 4, 3, 2, 1}; !reflect.DeepEqual(ids, want) {
		t.Errorf("up next = %v, want the interrupted file, then by path, all six although the audio lane has four slots: %v", ids, want)
	}
	for id := int64(1); id <= 6; id++ {
		if state := p.item(id).State; state != library.TranscodeNeeded {
			t.Errorf("item %d is %s after a preview, want needed", id, state)
		}
	}
	if len(p.queue.requests) != 0 {
		t.Errorf("a preview queued %d jobs, want none", len(p.queue.requests))
	}
	if other, _ := p.svc.UpNext(context.Background(), 99, "", 20); len(other) != 0 {
		t.Errorf("another library's preview = %v, want none", other)
	}
	if limited, _ := p.svc.UpNext(context.Background(), 3, "audio", 2); len(limited) != 2 {
		t.Errorf("limited preview = %d, want 2", len(limited))
	}
}

func TestUpNext_ListsTheWaitingFilesWithWhyTheyWaitWhateverHoldsThemBack(t *testing.T) {
	p := newPipeline(t, musicTarget(), nil)
	needed(p, 1, "a/1.flac", false)
	needed(p, 2, "b/2.flac", false)
	waiting := func() []string {
		got, err := p.svc.UpNext(context.Background(), 0, "", 20)
		if err != nil {
			t.Fatal(err)
		}
		var reasons []string
		for _, one := range got {
			reasons = append(reasons, one.Waiting)
		}
		return reasons
	}
	if got := waiting(); !reflect.DeepEqual(got, []string{"", ""}) {
		t.Fatalf("nothing holds them back, got %q", got)
	}
	_ = p.items.SaveHealth(context.Background(), library.TranscodeHealth{Kind: "audio", Mode: "backoff", BackoffUntil: p.clock.Now().Add(time.Hour).Unix()})
	if got := waiting(); !reflect.DeepEqual(got, []string{"backoff", "backoff"}) {
		t.Errorf("a kind in backoff: %q, want both listed as backoff", got)
	}
	p.settings.enabled = false
	if got := waiting(); !reflect.DeepEqual(got, []string{"library_off", "library_off"}) {
		t.Errorf("a library switched off: %q", got)
	}
	p.settings.global.Enabled = false
	if got := waiting(); !reflect.DeepEqual(got, []string{"switch_off", "switch_off"}) {
		t.Errorf("the master switch off: %q", got)
	}
}

func TestReadOnlyRoot_IsSkippedByTheDispatcherListedWithWhyAndRefusesTranscodeNowUnlessAWritableRootTakesTheCopy(t *testing.T) {
	p := newPipeline(t, musicTarget(), nil)
	needed(p, 1, "a/1.flac", false)
	p.settings.roots = []settings.RootFolder{{ID: 7, Path: "/lib", Online: true, Writable: false, WritableReason: "read-only file system"}}

	if err := p.svc.Dispatch(context.Background()); err != nil || len(fileJobs(p.queue)) != 0 {
		t.Fatalf("err %v, file jobs %v; want a file on a read-only root left alone", err, fileJobs(p.queue))
	}
	got, err := p.svc.UpNext(context.Background(), 0, "", 20)
	if err != nil || len(got) != 1 || got[0].Waiting != transcoder.WaitReadOnly {
		t.Errorf("up next = %+v, %v; want the file listed as waiting read_only", got, err)
	}
	if err := p.svc.RunNow(context.Background(), 1); !errors.Is(err, transcoder.ErrRunReadOnly) {
		t.Errorf("RunNow = %v, want ErrRunReadOnly", err)
	}
	if block, err := p.svc.ConversionBlock(context.Background(), 1); err != nil || block != transcoder.WaitReadOnly {
		t.Errorf("block = %q, %v", block, err)
	}
	if category, kind, block, found, err := p.svc.ConversionTarget(context.Background(), 1); err != nil || !found || block != transcoder.WaitReadOnly || kind != "audio" || category == 0 {
		t.Errorf("target = %d %q %q %v, %v; want the audio library and read_only", category, kind, block, found, err)
	}

	p.settings.roots = append(p.settings.roots, settings.RootFolder{ID: 8, Path: "/second", Online: true, Writable: true})
	if err := p.svc.Dispatch(context.Background()); err != nil || len(fileJobs(p.queue)) != 1 {
		t.Errorf("err %v, file jobs %v; want the file converted onto the library's writable root", err, fileJobs(p.queue))
	}
}

// A file judged for a graphics encoder that is gone would wait for ever: its queue has no place left.
func TestDispatch_AFileJudgedForAGPUThatIsGoneTakesTheProcessor(t *testing.T) {
	software := transcode.EncoderSupport{Working: true, TenBit: true}
	for name, c := range map[string]struct {
		hardware fakeHW
		lane     transcoder.Lane
		want     []string
	}{
		"gone":         {fakeHW{transcode.Software: software, transcode.QSV: {Working: false}}, transcoder.LaneCPU, []string{"transcode:1"}},
		"held at zero": {fakeHW{transcode.Software: software, transcode.QSV: software}, transcoder.LaneCPU, nil},
		"there":        {fakeHW{transcode.Software: software, transcode.QSV: software}, transcoder.LaneGPU, []string{"transcode:1"}},
	} {
		p := newPipeline(t, movieTarget(), c.hardware)
		p.settings.mediaType = "movie"
		needed(p, 1, "a/1.mkv", false)
		p.items.items[1].Kind, p.items.items[1].Lane = "video", "gpu"
		p.svc.Slots = transcoder.NewSlots(func(bool) map[transcoder.Lane]int { return map[transcoder.Lane]int{c.lane: 1} }, func() int { return 0 }, p.clock)
		if err := p.svc.Dispatch(t.Context()); err != nil {
			t.Fatal(err)
		}
		if got := fileJobs(p.queue); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: jobs = %v, want %v", name, got, c.want)
		}
	}
}
