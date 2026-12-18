package subtitles

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/subtitlesync"
	"github.com/makearr/Solarr/internal/metadata/subtitleprovider"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

type srtProvider struct{ fakeProvider }

func (*srtProvider) Download(context.Context, subtitleprovider.Candidate) (subtitleprovider.Subtitle, error) {
	return subtitleprovider.Subtitle{Name: "x.srt", Data: []byte("1\n00:00:10,000 --> 00:00:12,000\nHi\n")}, nil
}

type fixedSync struct {
	result subtitlesync.Result
	ok     bool
}

func (f fixedSync) Measure(context.Context, string, []byte) (subtitlesync.Result, bool) {
	return f.result, f.ok
}

func fetchWith(t *testing.T, sync Syncer) (string, *int64) {
	t.Helper()
	provider := &srtProvider{fakeProvider{key: "a"}}
	fetcher, _, fsys := newFetcher(t, provider)
	fetcher.Sync = sync
	candidate := Candidate{Candidate: subtitleprovider.Candidate{Provider: "a", ID: "1", Language: "en"}}
	track, err := fetcher.Fetch(t.Context(), film, candidate, nil)
	if err != nil {
		t.Fatal(err)
	}
	file, err := fsys.Open("/lib/Invented Film (2010)/Invented Film (2010).en.srt")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(file)
	return string(data), track.SyncOffsetMs
}

func TestFetcher_AConfidentShiftIsAppliedAndRecordedAnAlignedOneIsOnlyRecorded(t *testing.T) {
	data, offset := fetchWith(t, fixedSync{subtitlesync.Result{OffsetMs: -3000, Confidence: 0.9}, true})
	if data != "1\n00:00:07,000 --> 00:00:09,000\nHi\n" || offset == nil || *offset != -3000 {
		t.Errorf("shifted = %q, offset %v", data, offset)
	}
	data, offset = fetchWith(t, fixedSync{subtitlesync.Result{Aligned: true, Confidence: 0.9}, true})
	if data != "1\n00:00:10,000 --> 00:00:12,000\nHi\n" || offset == nil || *offset != 0 {
		t.Errorf("aligned = %q, offset %v", data, offset)
	}
	data, offset = fetchWith(t, fixedSync{subtitlesync.Result{OffsetMs: -3000, Confidence: 0.2}, true})
	if data != "1\n00:00:10,000 --> 00:00:12,000\nHi\n" || offset == nil || *offset != 0 {
		t.Errorf("unsure = %q, offset %v", data, offset)
	}
	data, offset = fetchWith(t, fixedSync{})
	if data != "1\n00:00:10,000 --> 00:00:12,000\nHi\n" || offset != nil {
		t.Errorf("unmeasured = %q, offset %v", data, offset)
	}
}

type pcmRunner struct {
	mediatool.Runner
	pcm  []byte
	args []string
}

func (r *pcmRunner) Run(_ context.Context, _ string, args ...string) ([]byte, error) {
	r.args = args
	return r.pcm, nil
}

// The audio is decoded by ffmpeg to mono 8 kHz and the cues, laid over its speech, say how late the subtitle is.
func TestAudioSyncer_MeasuresASubtitleAgainstDecodedAudio(t *testing.T) {
	const seconds = 600
	pcm := make([]byte, seconds*subtitlesync.SampleRate*2)
	var srt strings.Builder
	at := int64(125000)
	for index := range 50 {
		length := int64(1500 + (index*37)%2000)
		for sample := (at - 120000) * subtitlesync.SampleRate / 1000; sample < (at+length-120000)*subtitlesync.SampleRate/1000 && int(sample)*2+1 < len(pcm); sample++ {
			value := int16(6000)
			if sample%2 == 0 {
				value = -6000
			}
			pcm[sample*2], pcm[sample*2+1] = byte(value), byte(value>>8)
		}
		late := at + 2500
		fmt.Fprintf(&srt, "%d\n%s --> %s\nline\n\n", index+1, stampOf(late), stampOf(late+length))
		at += length + int64(800+(index*91)%3000)
	}
	runner := &pcmRunner{pcm: pcm}
	result, ok := AudioSyncer{Runner: runner}.Measure(t.Context(), "/lib/video.mkv", []byte(srt.String()))
	if !ok || result.Aligned || result.OffsetMs != -2500 || result.Confidence < 0.9 {
		t.Errorf("result = %+v (ok %v)", result, ok)
	}
	if !slices.Contains(runner.args, "8000") || !slices.Contains(runner.args, "/lib/video.mkv") {
		t.Errorf("ffmpeg args = %v", runner.args)
	}
}

func stampOf(ms int64) string {
	return fmt.Sprintf("%02d:%02d:%02d,%03d", ms/3600000, ms/60000%60, ms/1000%60, ms%1000)
}

type heard struct{ tracks []string }

func (h *heard) Downloaded(_ context.Context, _ library.VideoFile, track library.SubtitleTrack, _ Candidate) {
	h.tracks = append(h.tracks, track.FileName)
}

func TestFetcher_AWrittenSubtitleIsReported(t *testing.T) {
	provider := &srtProvider{fakeProvider{key: "a"}}
	fetcher, _, _ := newFetcher(t, provider)
	reporter := &heard{}
	fetcher.Reporter = reporter
	if _, err := fetcher.Fetch(t.Context(), film, Candidate{Candidate: subtitleprovider.Candidate{Provider: "a", ID: "1", Language: "en"}}, nil); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(reporter.tracks, []string{"Invented Film (2010).en.srt"}) {
		t.Errorf("reported %v", reporter.tracks)
	}
}
