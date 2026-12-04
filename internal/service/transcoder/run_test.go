package transcoder_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/transcode"
)

const trackSeconds = 200

func flacTrack() transcode.File {
	return transcode.File{
		Container: "flac", Duration: trackSeconds * time.Second, BitrateBps: 900_000,
		Streams: []transcode.Stream{{Index: 0, Type: transcode.StreamAudio, Codec: "flac", Channels: 2, SampleRate: 44100, BitrateBps: 900_000}},
	}
}

func m4aResult(size int) transcode.File {
	return transcode.File{
		Container: "mov,mp4,m4a,3gp,3g2,mj2", Duration: trackSeconds * time.Second, SizeBytes: int64(size), BitrateBps: int64(size) * 8 / trackSeconds,
		Streams: []transcode.Stream{{Index: 0, Type: transcode.StreamAudio, Codec: "aac", Channels: 2, SampleRate: 48000, BitrateBps: 128_000}},
	}
}

func musicPipeline(t *testing.T) *pipeline {
	t.Helper()
	p := newPipeline(t, musicTarget(), nil)
	p.add(t, 1, "Album/t1.flac", "audio", flacTrack(), 3_000_000)
	return p
}

func TestRunFile_ConvertsAFlacToTheTargetAndReplacesTheOriginalThroughTheBin(t *testing.T) {
	p := musicPipeline(t)
	p.outputs(t, []int{800_000}, m4aResult)
	if err := p.run(t, 1); err != nil {
		t.Fatal(err)
	}
	item := p.item(1)
	if item.State != library.TranscodeDone || item.OriginalRecycleID != 1 || item.ResultSizeBytes != 800_000 || item.Engine != "software" {
		t.Errorf("item = %+v, want done with the original in bin entry 1 and the result's size", item)
	}
	if p.exists("/lib/Album/t1.flac") || !p.exists("/lib/Album/t1.m4a") || !p.exists("/lib/recycle-bin/day/1-t1.flac") {
		t.Errorf("flac present %v, m4a present %v, bin copy present %v; want only the m4a in place and the flac in the bin", p.exists("/lib/Album/t1.flac"), p.exists("/lib/Album/t1.m4a"), p.exists("/lib/recycle-bin/day/1-t1.flac"))
	}
	if len(p.items.replaced) != 1 || p.items.replaced[0].NewRelPath != "Album/t1.m4a" || p.items.replaced[0].SizeBytes != 800_000 {
		t.Errorf("replaced = %+v, want the new path and size handed to the library", p.items.replaced)
	}
	if len(p.reported.done) != 1 || p.reported.done[0].OriginalBytes != 3_000_000 || p.reported.done[0].Passes != 1 {
		t.Errorf("reported = %+v, want one conversion of 3 MB in one pass", p.reported.done)
	}
	if p.exists("/lib/recycle-bin/.transcode/1.0.m4a") {
		t.Error("the work file was left behind")
	}
	if got := strings.Join(p.items.stages, ","); got != "recycling,placing," {
		t.Errorf("journal stages = %q, want recycling, placing, then cleared", got)
	}
	if item.ReplaceStage != "" || item.WorkPath != "" {
		t.Errorf("journal = %q %q, want it cleared", item.ReplaceStage, item.WorkPath)
	}
}

func TestRunFile_ALargerResultGoesDownTheLadderAndTheSecondPassIsAccepted(t *testing.T) {
	p := musicPipeline(t)
	p.outputs(t, []int{4_000_000, 800_000}, m4aResult)
	if err := p.run(t, 1); err != nil {
		t.Fatal(err)
	}
	if got := len(p.starter.Started()); got != 2 {
		t.Errorf("ffmpeg started %d times, want 2 passes", got)
	}
	if item := p.item(1); item.State != library.TranscodeDone || item.Pass != 1 {
		t.Errorf("item = %+v, want done on pass 1", item)
	}
	if len(p.reported.done) != 1 || p.reported.done[0].Passes != 2 {
		t.Errorf("reported = %+v, want two passes", p.reported.done)
	}
}

func TestRunFile_AResultThatStaysLargerFailsOnceTheLadderIsUsedUp(t *testing.T) {
	p := musicPipeline(t)
	p.outputs(t, []int{4_000_000}, m4aResult)
	if err := p.run(t, 1); err != nil {
		t.Fatal(err)
	}
	item := p.item(1)
	if item.State != library.TranscodeFailed || item.FailureCode != "result_larger" {
		t.Errorf("item = %+v, want failed with result_larger", item)
	}
	if !p.exists("/lib/Album/t1.flac") || p.exists("/lib/Album/t1.m4a") || p.exists("/lib/recycle-bin/.transcode/1.2.m4a") {
		t.Error("a refused conversion must leave the original alone and no result behind")
	}
	if got := len(p.starter.Started()); got != 3 {
		t.Errorf("ffmpeg started %d times, want the first pass and two extra", got)
	}
}

func TestRunFile_AnErrorCountsAnAttemptAndTheThirdOneFailsTheFile(t *testing.T) {
	p := musicPipeline(t)
	p.starter.Next = func([]string) transcode.FakeRun {
		return transcode.FakeRun{Err: &transcode.RunError{ExitCode: 1, LastLine: "boom"}, Reports: []transcode.Progress{{OutTime: 100 * time.Second}}}
	}
	for attempt := 1; attempt <= 3; attempt++ {
		if err := p.run(t, 1); err != nil {
			t.Fatal(err)
		}
		item := p.item(1)
		wantState := library.TranscodeNeeded
		if attempt == 3 {
			wantState = library.TranscodeFailed
		}
		if item.State != wantState || item.Attempts != int64(attempt) {
			t.Fatalf("attempt %d: item = %+v, want %s with %d attempts", attempt, item, wantState, attempt)
		}
		if attempt < 3 {
			_ = p.items.Transition(context.Background(), 1, library.TranscodeNeeded, library.TranscodeRunning, nil)
		}
	}
	if item := p.item(1); item.FailureCode != "error" || item.LastError == "" {
		t.Errorf("item = %+v, want the failure code error and the last line kept", item)
	}
}

func TestRunFile_ACancelledRunLeavesTheItemFirstInLineWithItsAttemptsUntouched(t *testing.T) {
	p := musicPipeline(t)
	block := make(chan struct{})
	p.starter.Next = func(args []string) transcode.FakeRun {
		p.writeFile(t, args[len(args)-1], 10)
		return transcode.FakeRun{Block: block}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- p.svc.RunFile(ctx, 1, nil) }()
	for len(p.starter.Started()) == 0 {
		time.Sleep(time.Millisecond)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("RunFile = %v, want the cancellation", err)
	}
	item := p.item(1)
	if item.State != library.TranscodeNeeded || !item.Interrupted || item.Attempts != 0 {
		t.Errorf("item = %+v, want needed, interrupted and no attempt spent", item)
	}
	if p.exists("/lib/recycle-bin/.transcode/1.0.m4a") || !p.exists("/lib/Album/t1.flac") {
		t.Error("an interrupted conversion must delete its output and keep the original")
	}
}

func TestRunFile_ASourceChangedDuringTheEncodeIsNotReplaced(t *testing.T) {
	p := musicPipeline(t)
	p.outputs(t, []int{800_000}, m4aResult)
	inner := p.starter.Next
	p.starter.Next = func(args []string) transcode.FakeRun {
		p.writeFile(t, "/lib/Album/t1.flac", 3_000_001)
		return inner(args)
	}
	if err := p.run(t, 1); err != nil {
		t.Fatal(err)
	}
	if item := p.item(1); item.State != library.TranscodeNeeded || item.Attempts != 0 {
		t.Errorf("item = %+v, want needed again with no attempt spent", item)
	}
	if len(p.bin.entries) != 0 || p.exists("/lib/recycle-bin/.transcode/1.0.m4a") {
		t.Error("nothing may be recycled or left over when the source changed")
	}
}

func TestRunFile_APathTheResultWouldTakeFailsTheFileBeforeAnythingMoves(t *testing.T) {
	p := musicPipeline(t)
	p.writeFile(t, "/lib/Album/t1.m4a", 5)
	p.outputs(t, []int{800_000}, m4aResult)
	if err := p.run(t, 1); err != nil {
		t.Fatal(err)
	}
	if item := p.item(1); item.State != library.TranscodeFailed || item.FailureCode != "path_taken" {
		t.Errorf("item = %+v, want failed with path_taken", item)
	}
	if !p.exists("/lib/Album/t1.flac") || len(p.bin.entries) != 0 {
		t.Error("the original must stay and nothing go to the bin")
	}
}

func TestRunFile_ADiskShortOfSpaceIsNotStartedAndHoldsItsRoot(t *testing.T) {
	p := musicPipeline(t)
	p.fs.SetDiskUsage(1<<30, 1_000_000)
	if err := p.run(t, 1); err != nil {
		t.Fatal(err)
	}
	if item := p.item(1); item.State != library.TranscodeNeeded {
		t.Errorf("item = %+v, want needed again", item)
	}
	if len(p.starter.Started()) != 0 {
		t.Error("ffmpeg must not start on a full disk")
	}
}

func TestRunFile_TheMasterSwitchGoingOffReleasesTheItem(t *testing.T) {
	p := musicPipeline(t)
	p.settings.global.Enabled = false
	if err := p.run(t, 1); err != nil {
		t.Fatal(err)
	}
	if item := p.item(1); item.State != library.TranscodeNeeded || len(p.starter.Started()) != 0 {
		t.Errorf("item = %+v, started %d, want needed and nothing started", item, len(p.starter.Started()))
	}
}

func TestRunFile_AFileAlreadyInTargetShapeIsNotNeededAndTwoPathsAreBlocked(t *testing.T) {
	p := newPipeline(t, musicTarget(), nil)
	p.add(t, 1, "Album/t1.m4a", "audio", m4aResult(3_000_000), 3_000_000)
	p.add(t, 2, "Album/t2.flac", "audio", flacTrack(), 3_000_000)
	p.items.paths[2] = append(p.items.paths[2], library.ObjectPath{RootFolderID: 7, RelPath: "Other/t2.flac"})
	for _, id := range []int64{1, 2} {
		if err := p.run(t, id); err != nil {
			t.Fatal(err)
		}
	}
	if item := p.item(1); item.State != library.TranscodeNotNeeded {
		t.Errorf("item 1 = %+v, want not_needed", item)
	}
	if item := p.item(2); item.State != library.TranscodeBlocked || item.FailureCode != "linked_copies" {
		t.Errorf("item 2 = %+v, want blocked with linked_copies", item)
	}
}

func filmSource() transcode.File {
	return transcode.File{
		Container: "matroska,webm", Duration: 20 * time.Second, BitrateBps: 4_000_000,
		Streams: []transcode.Stream{
			{Index: 0, Type: transcode.StreamVideo, Codec: "h264", Width: 1920, Height: 1080, FrameRate: 30, BitrateBps: 3_800_000, BitDepth: 8},
			{Index: 1, Type: transcode.StreamAudio, Codec: "aac", Language: "en", Channels: 2, SampleRate: 48000, BitrateBps: 128_000},
		},
	}
}

func mp4Result(size int) transcode.File {
	return transcode.File{
		Container: "mov,mp4,m4a,3gp,3g2,mj2", Duration: 20 * time.Second, SizeBytes: int64(size), BitrateBps: int64(size) * 8 / 20,
		Streams: []transcode.Stream{
			{Index: 0, Type: transcode.StreamVideo, Codec: "hevc", Width: 1920, Height: 1080, FrameRate: 30, BitrateBps: 1_500_000, BitDepth: 8},
			{Index: 1, Type: transcode.StreamAudio, Codec: "aac", Language: "en", Channels: 2, SampleRate: 48000, BitrateBps: 128_000},
		},
	}
}

func gpuFilm(t *testing.T, fallback bool) *pipeline {
	t.Helper()
	hardware := fakeHW{transcode.Software: {Working: true, TenBit: true}, transcode.QSV: {Working: true, TenBit: true}}
	p := newPipeline(t, movieTarget(), hardware)
	p.settings.setup = func(setup settings.TranscodeSetup) settings.TranscodeSetup {
		setup.Encode.AllowCPUFallback = fallback
		return setup
	}
	p.add(t, 1, "Film/f.mkv", "video", filmSource(), 10_000_000)
	return p
}

func scriptedStarts(t *testing.T, p *pipeline, runs ...func(out string) transcode.FakeRun) {
	t.Helper()
	call := 0
	p.starter.Next = func(args []string) transcode.FakeRun {
		run := runs[min(call, len(runs)-1)]
		call++
		return run(args[len(args)-1])
	}
}

func TestRunFile_AGPUStepThatFailsAtTwoPercentRetriesWithCPUDecodeThenHandsTheFileToTheSoftwareStep(t *testing.T) {
	p := gpuFilm(t, true)
	failing := func(string) transcode.FakeRun {
		return transcode.FakeRun{Err: &transcode.RunError{ExitCode: 1, LastLine: "no device"}, Reports: []transcode.Progress{{OutTime: 400 * time.Millisecond}}}
	}
	scriptedStarts(t, p, failing, failing,
		func(out string) transcode.FakeRun {
			p.writeFile(t, out, 4_000_000)
			p.prober.set(out, mp4Result(4_000_000))
			return transcode.FakeRun{Reports: []transcode.Progress{{OutTime: 20 * time.Second}}}
		})
	if err := p.run(t, 1); err != nil {
		t.Fatal(err)
	}
	starts := p.starter.Started()
	if item := p.item(1); item.State != library.TranscodeDone || item.Engine != "software" || len(starts) != 3 {
		t.Errorf("item = %+v after %d starts, want done by the software step after three", item, len(starts))
	}
	first, second, third := strings.Join(starts[0], " "), strings.Join(starts[1], " "), strings.Join(starts[2], " ")
	if !strings.Contains(first, "-hwaccel qsv") || !strings.Contains(first, "-hwaccel_output_format qsv") {
		t.Errorf("first start %q, want the source decoded on the QSV device", first)
	}
	if !strings.Contains(second, "hevc_qsv") || strings.Contains(second, "-hwaccel") || !strings.Contains(second, "hwupload") {
		t.Errorf("second start %q, want QSV encoding of a picture decoded on the CPU", second)
	}
	if strings.Contains(third, "hevc_qsv") {
		t.Errorf("third start %q, want the software encoder", third)
	}
}

func TestRunFile_AGPUStepThatFailsHalfWayIsAnErrorNotAStepDown(t *testing.T) {
	p := gpuFilm(t, true)
	scriptedStarts(t, p, func(string) transcode.FakeRun {
		return transcode.FakeRun{Err: &transcode.RunError{ExitCode: 1, LastLine: "gone"}, Reports: []transcode.Progress{{OutTime: 10 * time.Second}}}
	})
	if err := p.run(t, 1); err != nil {
		t.Fatal(err)
	}
	if item := p.item(1); item.State != library.TranscodeNeeded || item.Attempts != 1 || len(p.starter.Started()) != 1 {
		t.Errorf("item = %+v after %d starts, want one attempt spent and no second engine", item, len(p.starter.Started()))
	}
}

func TestRunFile_WithoutTheCPUFallbackAFailedGPUStepEndsTheRunAndABrokenEngineFailsTheFile(t *testing.T) {
	p := gpuFilm(t, false)
	scriptedStarts(t, p, func(string) transcode.FakeRun {
		return transcode.FakeRun{Err: &transcode.RunError{ExitCode: 1, LastLine: "no device"}, Reports: []transcode.Progress{{OutTime: 400 * time.Millisecond}}}
	})
	if err := p.run(t, 1); err != nil {
		t.Fatal(err)
	}
	if len(p.starter.Started()) != 2 {
		t.Errorf("started %d times, want the GPU step with the device decoding and again with the CPU decoding, no software encoder", len(p.starter.Started()))
	}
	broken := newPipeline(t, movieTarget(), fakeHW{transcode.Software: {Working: false}})
	broken.add(t, 1, "Film/f.mkv", "video", filmSource(), 10_000_000)
	if err := broken.run(t, 1); err != nil {
		t.Fatal(err)
	}
	if item := broken.item(1); item.State != library.TranscodeFailed || item.FailureCode != "engine_unavailable" {
		t.Errorf("item = %+v, want failed with engine_unavailable", item)
	}
}

func TestFreshPlan_ReadsTheFileNowAndLeavesRunningAndFinishedItemsAlone(t *testing.T) {
	p := musicPipeline(t)
	needed(p, 1, "Album/t1.flac", false)
	fresh, ok, err := p.svc.FreshPlan(context.Background(), 1)
	if err != nil || !ok || fresh.State != "needed" || fresh.PlanJSON == "" {
		t.Fatalf("fresh = %+v, %v, %v; want a needed plan from the file as it is now", fresh, ok, err)
	}
	p.prober.set("/lib/Album/t1.flac", m4aResult(800_000))
	if fresh, ok, _ = p.svc.FreshPlan(context.Background(), 1); !ok || fresh.State != "not_needed" {
		t.Errorf("after the file changed: %+v, %v; want not_needed", fresh, ok)
	}
	for _, state := range []library.TranscodeState{library.TranscodeRunning, library.TranscodeDone} {
		p.items.items[1].State = state
		if _, ok, _ := p.svc.FreshPlan(context.Background(), 1); ok {
			t.Errorf("state %s got a fresh plan; want the stored one", state)
		}
	}
}

func TestRunFile_SafeModeConvertsNothingAndReleasesTheItem(t *testing.T) {
	p := musicPipeline(t)
	p.outputs(t, []int{800_000}, m4aResult)
	p.svc.SafeMode = true
	if err := p.run(t, 1); err != nil {
		t.Fatal(err)
	}
	if item := p.item(1); item.State != library.TranscodeNeeded || !p.exists("/lib/Album/t1.flac") || p.exists("/lib/Album/t1.m4a") {
		t.Errorf("item %+v, original present %v; want it waiting, untouched", item, p.exists("/lib/Album/t1.flac"))
	}
}

func readOnlyLibrary(t *testing.T, writable bool) *pipeline {
	t.Helper()
	p := musicPipeline(t)
	p.settings.roots = []settings.RootFolder{{ID: 7, Path: "/lib", Online: true, Writable: true, ReadOnly: true}}
	if writable {
		p.settings.roots = append(p.settings.roots, settings.RootFolder{ID: 8, Path: "/lib2", Online: true, Writable: true})
		total, free := int64(1_000_000_000), int64(900_000_000)
		p.settings.roots[1].TotalBytes, p.settings.roots[1].FreeBytes = &total, &free
	}
	return p
}

// A file on a read-only root is converted onto the library's writable root; the original stays where it is, untouched,
// out of the recycle bin, and the library is told of a copy, not of a replacement.
func TestRunFile_AFileOnAReadOnlyRootIsConvertedOntoTheWritableOneAndTheOriginalIsLeftAlone(t *testing.T) {
	p := readOnlyLibrary(t, true)
	p.outputs(t, []int{800_000}, m4aResult)
	if err := p.run(t, 1); err != nil {
		t.Fatal(err)
	}
	item := p.item(1)
	if item.State != library.TranscodeDone || item.ResultSizeBytes != 800_000 || item.OriginalRecycleID != 0 {
		t.Errorf("item = %+v, want done with the result's size and no recycle entry", item)
	}
	if !p.exists("/lib/Album/t1.flac") || !p.exists("/lib2/Album/t1.m4a") || p.exists("/lib/Album/t1.m4a") {
		t.Errorf("original present %v, copy on the writable root %v, copy on the read-only root %v; want the original kept and the copy elsewhere",
			p.exists("/lib/Album/t1.flac"), p.exists("/lib2/Album/t1.m4a"), p.exists("/lib/Album/t1.m4a"))
	}
	if len(p.bin.entries) != 0 || len(p.items.replaced) != 0 {
		t.Errorf("bin entries %d, replacements %d; want the original neither recycled nor replaced", len(p.bin.entries), len(p.items.replaced))
	}
	if len(p.items.copies) != 1 || p.items.copies[0].OriginalID != 1 || p.items.copies[0].RootFolderID != 8 || p.items.copies[0].RelPath != "Album/t1.m4a" || p.items.copies[0].SizeBytes != 800_000 {
		t.Errorf("copies = %+v, want one on root 8 at Album/t1.m4a of 800000 bytes", p.items.copies)
	}
	if p.exists("/lib2/recycle-bin/.transcode/1.0.m4a") || p.exists("/lib/recycle-bin/.transcode/1.0.m4a") {
		t.Error("the work file was left behind")
	}
}

// With no writable root in the library there is nowhere to put the copy: the file is released untouched and its root held back.
func TestRunFile_AReadOnlyRootWithNoWritableOneInTheLibraryIsLeftAlone(t *testing.T) {
	p := readOnlyLibrary(t, false)
	if err := p.run(t, 1); err != nil {
		t.Fatal(err)
	}
	if item := p.item(1); item.State != library.TranscodeNeeded || len(p.starter.Started()) != 0 || len(p.items.copies) != 0 || !p.exists("/lib/Album/t1.flac") {
		t.Errorf("item = %+v, started %d, copies %d; want the file released and untouched", item, len(p.starter.Started()), len(p.items.copies))
	}
}

type detectingProber struct {
	*fakeProber
	answer bool
	fail   bool
	asked  int
}

func (d *detectingProber) DetectInterlaced(context.Context, string, float64) (bool, error) {
	d.asked++
	if d.fail {
		return false, errors.New("idet failed")
	}
	return d.answer, nil
}

func TestRunFile_AutoDeinterlaceAsksIdetWhateverTheFlagSaysAndKeepsTheAnswer(t *testing.T) {
	for _, flagged := range []bool{false, true} {
		p := newPipeline(t, movieTarget(), nil)
		source := filmSource()
		source.Streams[0].Interlaced = flagged
		p.add(t, 1, "Film/f.mkv", "video", source, 10_000_000)
		detector := &detectingProber{fakeProber: p.prober, answer: !flagged}
		p.svc.Prober = detector
		scriptedStarts(t, p, func(out string) transcode.FakeRun {
			p.writeFile(t, out, 4_000_000)
			p.prober.set(out, mp4Result(4_000_000))
			return transcode.FakeRun{Reports: []transcode.Progress{{OutTime: 20 * time.Second}}}
		})
		if err := p.run(t, 1); err != nil {
			t.Fatal(err)
		}
		joined := strings.Join(p.starter.Started()[0], " ")
		if detector.asked != 1 || strings.Contains(joined, "bwdif") != !flagged {
			t.Errorf("flag %v: idet asked %d times, deinterlaced %v; want one check and idet's answer to win", flagged, detector.asked, strings.Contains(joined, "bwdif"))
		}
	}
}

func TestRunFile_AutoDeinterlaceFallsBackToTheFlagWhenIdetFails(t *testing.T) {
	p := newPipeline(t, movieTarget(), nil)
	source := filmSource()
	source.Streams[0].Interlaced = true
	p.add(t, 1, "Film/f.mkv", "video", source, 10_000_000)
	p.svc.Prober = &detectingProber{fakeProber: p.prober, fail: true}
	scriptedStarts(t, p, func(out string) transcode.FakeRun {
		p.writeFile(t, out, 4_000_000)
		p.prober.set(out, mp4Result(4_000_000))
		return transcode.FakeRun{Reports: []transcode.Progress{{OutTime: 20 * time.Second}}}
	})
	if err := p.run(t, 1); err != nil {
		t.Fatal(err)
	}
	if joined := strings.Join(p.starter.Started()[0], " "); !strings.Contains(joined, "bwdif") {
		t.Errorf("args %q lack the deinterlace filter; the flag should apply when idet fails", joined)
	}
}

func TestRunFile_AReadOnlyModeHoldsTheItemWithoutAFailureAndItResumesWhenTheModeEnds(t *testing.T) {
	p := musicPipeline(t)
	p.outputs(t, []int{800_000}, m4aResult)
	held := "read_only_mode"
	p.svc.HeldReason = func() string { return held }
	if err := p.run(t, 1); err != nil {
		t.Fatal(err)
	}
	if item := p.item(1); item.State != library.TranscodeNeeded || item.Attempts != 0 || item.FailureCode != "" || len(p.starter.Started()) != 0 {
		t.Errorf("item %+v, %d starts; want it waiting with no attempt spent and nothing started", item, len(p.starter.Started()))
	}
	if reason := p.svc.Held(); reason != "read_only_mode" {
		t.Errorf("Held = %q, want read_only_mode", reason)
	}
	held = ""
	if reason := p.svc.Held(); reason != "" {
		t.Errorf("Held = %q after the mode ended, want none", reason)
	}
}

// A file whose item could not be read when its job started is put back for the next dispatch, not left running.
func TestRunFile_ATransientReadFailureReleasesTheRunningItem(t *testing.T) {
	p := newPipeline(t, musicTarget(), nil)
	p.items.items[1] = &library.TranscodeItem{MediaObjectID: 1, CategoryID: 3, Kind: "audio", State: library.TranscodeRunning}
	p.items.getErr = errors.New("database busy")
	if err := p.svc.RunFile(context.Background(), 1, nil); err == nil {
		t.Fatal("RunFile hid the read failure")
	}
	if got := p.item(1).State; got != library.TranscodeNeeded {
		t.Errorf("state = %q, want needed so the next dispatch retries it", got)
	}
}

// usageByRoot answers the free space of each root separately, or an error for the root named in failing.
type usageByRoot struct {
	fsx.FS
	free    map[string]int64
	failing string
}

func (u usageByRoot) DiskUsage(root string) (int64, int64, error) {
	if root == u.failing {
		return 0, 0, errors.New("statfs failed")
	}
	return 1 << 40, u.free[root], nil
}

// The conversion writes under the work root, so that is the filesystem whose space decides; an unreadable capacity stops it.
func TestRunFile_TheSpaceCheckLooksAtTheRootTheOutputIsWrittenTo(t *testing.T) {
	for _, tc := range []struct {
		name    string
		usage   usageByRoot
		started bool
	}{
		{"low destination", usageByRoot{free: map[string]int64{"/lib": 1 << 40, "/lib2": 1_000_000}}, false},
		{"low read-only source only", usageByRoot{free: map[string]int64{"/lib": 1_000_000, "/lib2": 1 << 40}}, true},
		{"unreadable destination capacity", usageByRoot{free: map[string]int64{"/lib": 1 << 40, "/lib2": 1 << 40}, failing: "/lib2"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := readOnlyLibrary(t, true)
			p.outputs(t, []int{800_000}, m4aResult)
			tc.usage.FS = p.fs
			p.svc.FS = tc.usage
			if err := p.run(t, 1); err != nil {
				t.Fatal(err)
			}
			if got := len(p.starter.Started()) > 0; got != tc.started {
				t.Errorf("encode started = %v, want %v", got, tc.started)
			}
		})
	}
}

// A file already at the copy's place that is not this conversion's output is a collision: both files stay.
func TestRunFile_ASameSizeStrangerAtTheCopysPlaceIsACollisionAndBothFilesStay(t *testing.T) {
	p := readOnlyLibrary(t, true)
	p.outputs(t, []int{800_000}, m4aResult)
	if err := p.fs.MkdirAll("/lib2/Album", 0o755); err != nil {
		t.Fatal(err)
	}
	stranger, err := p.fs.Create("/lib2/Album/t1.m4a")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = stranger.Write(bytes.Repeat([]byte("stranger"), 100_000))
	_ = stranger.Close()
	if err := p.run(t, 1); err != nil {
		t.Fatal(err)
	}
	if item := p.item(1); item.State != library.TranscodeFailed || item.FailureCode != "path_taken" {
		t.Errorf("item = %+v, want failed with path_taken", item)
	}
	if len(p.items.copies) != 0 {
		t.Errorf("copies = %+v, want the stranger not registered as the conversion", p.items.copies)
	}
	if !p.exists("/lib2/Album/t1.m4a") || !p.exists("/lib2/recycle-bin/.transcode/1.0.m4a") {
		t.Error("the existing file or the new output was thrown away")
	}
}

func TestRunFile_APictureTheDeviceCannotDecodeIsDecodedOnTheCPUFromTheFirstStart(t *testing.T) {
	hardware := fakeHW{transcode.Software: {Working: true, TenBit: true}, transcode.QSV: {Working: true, TenBit: true}}
	p := newPipeline(t, movieTarget(), hardware)
	source := filmSource()
	source.Streams[0].BitDepth = 10 // 10-bit H.264 has no hardware decoder
	p.add(t, 1, "Film/f.mkv", "video", source, 10_000_000)
	scriptedStarts(t, p, func(out string) transcode.FakeRun {
		p.writeFile(t, out, 4_000_000)
		p.prober.set(out, mp4Result(4_000_000))
		return transcode.FakeRun{Reports: []transcode.Progress{{OutTime: 20 * time.Second}}}
	})
	if err := p.run(t, 1); err != nil {
		t.Fatal(err)
	}
	starts := p.starter.Started()
	if len(starts) != 1 || strings.Contains(strings.Join(starts[0], " "), "-hwaccel") || !strings.Contains(strings.Join(starts[0], " "), "hevc_qsv") {
		t.Errorf("starts = %v, want one QSV encode of a CPU-decoded picture", starts)
	}
}
