package transcoder_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/service/transcoder"
)

func TestRunNow_EncodesAFileAlreadyAtTheTargetWithTheMasterSwitchAndTheLibraryOffAheadOfTheQueue(t *testing.T) {
	p := newPipeline(t, musicTarget(), nil)
	p.add(t, 1, "Album/t1.m4a", "audio", m4aResult(3_000_000), 3_000_000)
	p.items.items[1].State = library.TranscodeNotNeeded
	p.settings.global.Enabled, p.settings.enabled = false, false
	p.outputs(t, []int{2_900_000}, m4aResult)

	if err := p.svc.RunNow(t.Context(), 1); err != nil {
		t.Fatal(err)
	}
	if len(p.queue.requests) != 1 || p.queue.requests[0].Priority != jobs.PriorityInteractive || p.queue.requests[0].ActionKey != "transcode:1" {
		t.Fatalf("queued = %+v, want one conversion at interactive priority", p.queue.requests)
	}
	if item := p.item(1); item.State != library.TranscodeRunning || !strings.Contains(item.OverrideJSON, `"force":true`) {
		t.Fatalf("item = %+v, want running and forced", item)
	}
	if err := p.run(t, 1); err != nil {
		t.Fatal(err)
	}
	item := p.item(1)
	if item.State != library.TranscodeDone || len(p.starter.Started()) != 1 || !strings.Contains(item.ReasonsJSON, `"forced_by_user"`) {
		t.Errorf("item = %+v, started %d; want a finished encode of the matching file with the forced reason", item, len(p.starter.Started()))
	}
}

func TestRunNow_AFileNeverJudgedAndAFailedOneBothStartAndARunningOneIsRefused(t *testing.T) {
	p := newPipeline(t, musicTarget(), nil)
	p.add(t, 1, "Album/t1.flac", "audio", flacTrack(), 3_000_000)
	delete(p.items.items, 1)
	p.add(t, 2, "Album/t2.flac", "audio", flacTrack(), 3_000_000)
	p.items.items[2].State = library.TranscodeFailed
	p.items.items[2].Attempts = 3
	p.add(t, 3, "Album/t3.flac", "audio", flacTrack(), 3_000_000)

	for _, id := range []int64{1, 2} {
		if err := p.svc.RunNow(t.Context(), id); err != nil {
			t.Fatalf("file %d: %v", id, err)
		}
		if item := p.item(id); item.State != library.TranscodeRunning || item.Attempts != 0 {
			t.Errorf("file %d = %+v, want running with its attempts reset", id, item)
		}
	}
	if err := p.svc.RunNow(t.Context(), 3); !errors.Is(err, transcoder.ErrRunAlreadyRunning) {
		t.Errorf("a running file: %v, want ErrRunAlreadyRunning", err)
	}
}

func TestRunNow_RefusesAFileWhoseLibraryHasNoTargetOrWhoseSourceIsGone(t *testing.T) {
	p := newPipeline(t, comicTarget(), nil)
	p.settings.mediaType = "book"
	p.add(t, 1, "Series/a.cbz", "comic", flacTrack(), 1000)
	p.items.items[1].State = library.TranscodeNeeded
	if err := p.svc.RunNow(t.Context(), 1); !errors.Is(err, transcoder.ErrRunNoTarget) {
		t.Errorf("a comic library: %v, want ErrRunNoTarget", err)
	}
	q := newPipeline(t, musicTarget(), nil)
	if err := q.svc.RunNow(t.Context(), 99); !errors.Is(err, transcoder.ErrRunUnavailable) {
		t.Errorf("an unknown file: %v, want ErrRunUnavailable", err)
	}
}
