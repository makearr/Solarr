package transcoder_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/transcode"
	"github.com/makearr/Solarr/internal/service/transcoder"
)

func TestAnalyze_FitsEveryShapeIntoTheTargetsBox(t *testing.T) {
	for _, c := range []struct{ width, height, wantWidth, wantHeight int }{
		{2560, 1440, 1920, 1080}, {3440, 1440, 1920, 804}, {1920, 1440, 1440, 1080}, {1440, 2560, 1080, 1920}, {2160, 3840, 1080, 1920}, {3840, 2160, 1920, 1080},
		{1080, 1920, 1080, 1920}, {2048, 1080, 2048, 1080}, {1920, 1088, 1920, 1088}, {1280, 720, 1280, 720},
	} {
		target := movieTarget()
		file := sized(transcode.File{Container: "mp4", Streams: []transcode.Stream{video("hevc", c.width, c.height, 25, 1900)}}, target, 1)
		plan := analyze(file, target)
		larger := c.width != c.wantWidth || c.height != c.wantHeight
		if got := slices.Contains(codes(plan.Reasons), transcoder.ReasonResolution); got != larger {
			t.Errorf("%dx%d: resolution reason %v, want %v", c.width, c.height, got, larger)
			continue
		}
		file.Streams[0].Codec = "h264"
		out := analyze(file, target).Video[0]
		if out.Width != c.wantWidth || out.Height != c.wantHeight {
			t.Errorf("%dx%d became %dx%d, want %dx%d", c.width, c.height, out.Width, out.Height, c.wantWidth, c.wantHeight)
		}
	}
}

func TestAnalyze_CommentaryNeverStandsInForALanguage(t *testing.T) {
	target := movieTarget()
	commentary := audio(2, "aac", "ja", 2, 48000, 96)
	commentary.Commentary = true
	untagged := audio(3, "aac", "", 2, 48000, 96)
	untagged.Commentary = true
	file := sized(transcode.File{Container: "mkv", Streams: []transcode.Stream{video("hevc", 1920, 1080, 25, 1900), audio(1, "aac", "en", 2, 48000, 128), commentary, untagged}}, target, 1)
	if plan := analyze(file, target); len(plan.Audio) != 1 || plan.Audio[0].Index != 1 || len(plan.Dropped) != 2 {
		t.Errorf("audio %+v, dropped %+v; want the film's own sound alone", plan.Audio, plan.Dropped)
	}
	file.Streams = []transcode.Stream{file.Streams[0], commentary}
	if plan := analyze(file, target); len(plan.Audio) != 1 {
		t.Errorf("audio %+v; want the only track kept, commentary or not", plan.Audio)
	}
}

func TestAnalyze_TenBitAndCropFollowTheSetup(t *testing.T) {
	target := movieTarget()
	file := sized(transcode.File{Container: "mkv", Streams: []transcode.Stream{video("h264", 3840, 2160, 25, 1900)}}, target, 1)
	file.Streams[0].Crop = &transcode.Crop{Width: 3840, Height: 1600, Y: 280}
	setup := settings.DefaultTranscodeSetup(target)
	if out := transcoder.Analyze(file, target, setup, transcoder.Languages{}).Video[0]; out.Crop != nil || out.BitDepth != 8 || out.Height != 1080 {
		t.Errorf("by default %+v; want 8 bit and the whole picture", out)
	}
	setup.Streams.CropBlackBars, setup.Encode.TenBit = true, true
	if out := transcoder.Analyze(file, target, setup, transcoder.Languages{}).Video[0]; out.Crop == nil || out.BitDepth != 10 || out.Width != 1920 || out.Height != 800 {
		t.Errorf("switched on %+v; want 10 bit, cropped and scaled to 1920x800", out)
	}
	target.VideoCodec = "h264"
	if out := transcoder.AnalyzeForced(file, target, setup, transcoder.Languages{}).Video[0]; out.BitDepth != 8 {
		t.Errorf("H.264 depth = %d, want 8", out.BitDepth)
	}
}

func TestCheck_ALongFileMayDifferByAShareOfItsLength(t *testing.T) {
	target := movieTarget()
	setup := settings.DefaultTranscodeSetup(target)
	setup.Check.Smaller, setup.Check.WithinRange = false, false
	original := transcode.File{Duration: 1000 * time.Second, SizeBytes: 100}
	for seconds, accepted := range map[int]bool{995: true, 994: false} {
		result := transcode.File{Duration: time.Duration(seconds) * time.Second, SizeBytes: 50, Streams: []transcode.Stream{video("hevc", 1920, 1080, 25, 1)}}
		if got := transcoder.Check(original, result, target, setup, transcoder.Plan{Video: []transcoder.StreamPlan{{}}}); got.Accepted != accepted {
			t.Errorf("%d of 1000 s: accepted %v, want %v (%+v)", seconds, got.Accepted, accepted, got.Failures)
		}
	}
}

func TestLibraryLanguages_ALibrarysOwnListsWin(t *testing.T) {
	target := movieTarget()
	one := settings.TranscodeLibrary{Target: &target}
	if got := transcoder.LibraryLanguages(one, []string{"de"}); !slices.Equal(got.Audio, []string{"en", "ja"}) || len(got.Subtitles) != 0 {
		t.Errorf("without lists %+v, want the target's", got)
	}
	one.KeepAudio, one.KeepSubtitles = []string{"th"}, []string{"en"}
	if got := transcoder.LibraryLanguages(one, []string{"de"}); !slices.Equal(got.Audio, []string{"th"}) || !slices.Equal(got.Subtitles, []string{"en"}) {
		t.Errorf("with lists %+v, want the library's", got)
	}
}

const filmSeconds = 6000

// samplePipeline is a film of 6000 s and 1.5 GB (2000 kbit/s) whose samples and full encodes have the scripted sizes.
func samplePipeline(t *testing.T, sampleBytes []int, fullBytes int) *pipeline {
	t.Helper()
	target := movieTarget()
	p := newPipeline(t, target, nil)
	source := transcode.File{Container: "mkv", Duration: filmSeconds * time.Second, Streams: []transcode.Stream{video("h264", 1920, 1080, 25, 1870), audio(1, "aac", "en", 2, 48000, 128)}}
	p.add(t, 1, "Film/film.mkv", "video", source, 4_000_000)
	// Sizes are a thousandth, and so is the target, to keep the files small.
	p.settings.target.VideoBitrateKbps, p.settings.target.AudioBitrateKbps = ptr(4), ptr(0)
	samples := 0
	p.starter.Next = func(args []string) transcode.FakeRun {
		out := args[len(args)-1]
		if strings.Contains(out, ".sample.") {
			p.writeFile(t, out, sampleBytes[min(samples/3, len(sampleBytes)-1)])
			samples++
			return transcode.FakeRun{}
		}
		p.writeFile(t, out, fullBytes)
		p.prober.set(out, transcode.File{Container: "mp4", Duration: filmSeconds * time.Second, SizeBytes: int64(fullBytes), Streams: []transcode.Stream{video("hevc", 1920, 1080, 25, 1), audio(1, "aac", "en", 2, 48000, 128)}})
		return transcode.FakeRun{}
	}
	p.prober.mu.Lock()
	defer p.prober.mu.Unlock()
	file := p.prober.files["/lib/Film/film.mkv"]
	file.Streams[1].BitrateBps = 0
	p.prober.files["/lib/Film/film.mkv"] = file
	return p
}

func TestProduce_TranscodeNowEncodesAFilmWhoseSamplesPromiseNoGain(t *testing.T) {
	p := samplePipeline(t, []int{22_500}, 3_000_000)
	p.items.items[1].OverrideJSON = `{"force":true}`
	if err := p.run(t, 1); err != nil {
		t.Fatal(err)
	}
	if _, full := crfs(p); len(full) != 1 {
		t.Errorf("full encodes at %v, want one", full)
	}
}

func TestProduce_AShortFilmIsNotSampled(t *testing.T) {
	p := samplePipeline(t, []int{22_500}, 3_000_000)
	p.prober.mu.Lock()
	file := p.prober.files["/lib/Film/film.mkv"]
	file.Duration = 400 * time.Second
	p.prober.files["/lib/Film/film.mkv"] = file
	p.prober.mu.Unlock()
	if err := p.run(t, 1); err != nil {
		t.Fatal(err)
	}
	if samples, full := crfs(p); len(samples) != 0 || len(full) == 0 {
		t.Errorf("samples at %v, full at %v; want no samples", samples, full)
	}
}

func crfs(p *pipeline) (samples, full []string) {
	for _, args := range p.starter.Started() {
		at := slices.Index(args, "-crf")
		if strings.Contains(args[len(args)-1], ".sample.") {
			samples = append(samples, args[at+1])
		} else {
			full = append(full, args[at+1])
		}
	}
	return samples, full
}

func TestProduce_SamplesPickThePassBeforeTheWholeFilmIsEncoded(t *testing.T) {
	// 45 s of samples: 3 x 7500 bytes promise 3 MB (4 kbit/s), 3 x 22500 promise 9 MB.
	p := samplePipeline(t, []int{22_500, 7_500}, 3_000_000)
	if err := p.run(t, 1); err != nil {
		t.Fatal(err)
	}
	samples, full := crfs(p)
	if !slices.Equal(samples, []string{"28", "28", "28", "30", "30", "30"}) || !slices.Equal(full, []string{"30"}) {
		t.Errorf("samples at %v, full at %v; want two rounds of samples and one full encode at 30", samples, full)
	}
	if item := p.item(1); item.State != library.TranscodeDone || p.exists("/lib/recycle-bin/.transcode/1.sample.mkv") {
		t.Errorf("item %+v; want done and no sample left", item)
	}
}

func TestProduce_AFilmThatWouldNotShrinkIsNotEncodedAtAll(t *testing.T) {
	p := samplePipeline(t, []int{22_500}, 3_000_000)
	if err := p.run(t, 1); err != nil {
		t.Fatal(err)
	}
	if _, full := crfs(p); len(full) != 0 {
		t.Errorf("full encodes at %v, want none", full)
	}
	if item := p.item(1); item.State != library.TranscodeFailed || item.FailureCode != string(transcoder.ReasonResultLarger) || !p.exists("/lib/Film/film.mkv") {
		t.Errorf("item %+v; want failed as larger with the original in place", item)
	}
}

func TestProduce_FailedSamplesLeaveTheConversionAsItWas(t *testing.T) {
	p := samplePipeline(t, []int{7_500}, 3_000_000)
	script := p.starter.Next
	p.starter.Next = func(args []string) transcode.FakeRun {
		if strings.Contains(args[len(args)-1], ".sample.") {
			return transcode.FakeRun{Err: errors.New("no")}
		}
		return script(args)
	}
	if err := p.run(t, 1); err != nil {
		t.Fatal(err)
	}
	if _, full := crfs(p); !slices.Equal(full, []string{"28"}) || p.item(1).State != library.TranscodeDone {
		t.Errorf("full at %v, item %+v; want one encode at the setup's quality", full, p.item(1))
	}
}

// damagedProber is a prober whose file has decode errors.
type damagedProber struct {
	*fakeProber
	complaints int
}

func (d damagedProber) DecodeErrors(context.Context, string, int) (int, error) {
	return d.complaints, nil
}

func TestProduce_ADamagedTrackIsNotConverted(t *testing.T) {
	for complaints, want := range map[int]library.TranscodeState{0: library.TranscodeDone, 2: library.TranscodeFailed} {
		p := musicPipeline(t)
		p.outputs(t, []int{800_000}, m4aResult)
		p.svc.Prober = damagedProber{p.prober, complaints}
		if err := p.run(t, 1); err != nil {
			t.Fatal(err)
		}
		if item := p.item(1); item.State != want || (complaints > 0) != (item.FailureCode == string(transcoder.ReasonSourceDamaged)) || p.exists("/lib/Album/t1.flac") != (complaints > 0) {
			t.Errorf("%d complaints: %+v, want %s", complaints, item, want)
		}
	}
}

func TestProduce_ADamagedTrackIsConvertedWhenAskedTo(t *testing.T) {
	for name, ask := range map[string]func(*pipeline){
		"check off": func(p *pipeline) {
			p.settings.setup = func(setup settings.TranscodeSetup) settings.TranscodeSetup {
				setup.Check.DecodeSource = false
				return setup
			}
		},
		"transcode now": func(p *pipeline) { p.items.items[1].OverrideJSON = `{"force":true}` },
	} {
		p := musicPipeline(t)
		p.outputs(t, []int{800_000}, m4aResult)
		p.svc.Prober = damagedProber{p.prober, 2}
		ask(p)
		if err := p.run(t, 1); err != nil {
			t.Fatal(err)
		}
		if item := p.item(1); item.State != library.TranscodeDone {
			t.Errorf("%s: %+v, want done", name, item)
		}
	}
}

func TestAnalyze_ChangedLanguagesOfALibraryJudgeItsFilesAgain(t *testing.T) {
	seen := map[int64]bool{}
	for _, keep := range [][]string{nil, {"en"}, {"en", "de"}} {
		items := newMemItems()
		items.objects = []library.ObjectToAnalyze{{MediaObjectID: 1, Kind: "audio", RootFolderID: 7}}
		items.facts[1] = library.ObjectFacts{MediaObjectID: 1, Measured: true, Container: "flac", AudioCodec: "flac", AudioChannels: "2.0", SampleRate: 44100, DurationMs: 200000, SizeBytes: 30_000_000, OverallBitrate: 1_000_000}
		service := analyzeService(items, true, true)
		service.Settings.(*memSettings).keepAudio = keep
		if err := service.Analyze(t.Context(), 3, nil); err != nil {
			t.Fatal(err)
		}
		if len(items.judged) != 1 || seen[items.judged[0].SetupRevision] {
			t.Errorf("keep %v: judged %+v, want one item under a revision of its own", keep, items.judged)
			continue
		}
		seen[items.judged[0].SetupRevision] = true
	}
}
