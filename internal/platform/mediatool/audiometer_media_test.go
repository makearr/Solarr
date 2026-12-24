package mediatool_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// Probe the exact output the measurements read, so a changed ffmpeg shows up here.
func TestDecodeAudio_AgainstRealFFmpeg(t *testing.T) {
	requireFFmpeg(t)
	directory := t.TempDir()
	path := filepath.Join(directory, "padded.flac")
	command := exec.CommandContext(t.Context(), "ffmpeg", "-v", "error", "-y", "-f", "lavfi", "-i", "sine=frequency=440:duration=3:sample_rate=44100",
		"-af", "apad=pad_dur=6", "-c:a", "flac", "-metadata", "title=Permission denied [error]", path)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("generate: %v: %s", err, output)
	}
	report, err := mediatool.New(nil, 1).DecodeAudio(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	if report.Samples != 9*44100 || report.Errors != 0 {
		t.Errorf("report = %+v, want 9 s of samples and no errors", report)
	}
	if report.Silence < 5900*time.Millisecond || report.Silence > 6100*time.Millisecond {
		t.Errorf("silence = %s, want the 6 s padded at the end", report.Silence)
	}
	level, err := mediatool.New(nil, 1).MeanVolume(t.Context(), path, 0, 3, mediatool.BandTop, false)
	if err != nil || level > -85 {
		t.Errorf("a 440 Hz tone above 19.5 kHz = %v, %v, want below -85 dB", level, err)
	}
	if _, err := mediatool.New(nil, 1).DecodeAudio(t.Context(), filepath.Join(directory, "gone.flac")); err == nil {
		t.Error("a file that is not there was measured")
	}
	if err := os.WriteFile(filepath.Join(directory, "junk.flac"), []byte("not audio"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := mediatool.New(nil, 1).DecodeAudio(t.Context(), filepath.Join(directory, "junk.flac")); err == nil {
		t.Error("a file that is no audio was measured")
	}
}
