package audiofacts_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/makearr/Solarr/internal/identify/audiotruth"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/mediatool"
	"github.com/makearr/Solarr/internal/scanning/audiofacts"
)

func ffmpeg(t *testing.T, args ...string) {
	t.Helper()
	if output, err := exec.CommandContext(t.Context(), "ffmpeg", append([]string{"-v", "error", "-y"}, args...)...).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg %v: %v: %s", args, err, output)
	}
}

// noise is 20 s of full-band noise, the genuine article: something at every frequency up to the file's limit.
func noise(t *testing.T, path, rate string) {
	t.Helper()
	ffmpeg(t, "-f", "lavfi", "-i", "anoisesrc=color=white:amplitude=0.3:duration=20:sample_rate="+rate, "-ac", "2", "-c:a", "flac", path)
}

// fromMP3 is the same through a 128 kbps encoder and back into a lossless file.
func fromMP3(t *testing.T, source, path, rate string) {
	t.Helper()
	lossy := source + ".mp3"
	ffmpeg(t, "-i", source, "-c:a", "libmp3lame", "-b:a", "128k", "-ar", "44100", lossy)
	ffmpeg(t, "-i", lossy, "-ar", rate, "-c:a", "flac", path)
}

func rewrite(t *testing.T, source, path string, change func([]byte) []byte) {
	t.Helper()
	content, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, change(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

type verdict struct {
	Truncated, Silent, Corrupt bool
	Origin                     audiotruth.Origin
	MD5                        audiotruth.MD5State
}

// The corpus of P2.1: one generated file per fault, measured with the shipped tools.
func TestMeasure_TheCorpus(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not on PATH: make test-media has it")
	}
	directory := t.TempDir()
	at := func(name string) string { return filepath.Join(directory, name) }
	noise(t, at("genuine.flac"), "44100")
	noise(t, at("hires.flac"), "192000")
	fromMP3(t, at("genuine.flac"), at("fake.flac"), "44100")
	fromMP3(t, at("genuine.flac"), at("fake192.flac"), "192000")
	rewrite(t, at("genuine.flac"), at("truncated.flac"), func(b []byte) []byte { return b[:len(b)/3] })
	ffmpeg(t, "-f", "lavfi", "-i", "anoisesrc=amplitude=0.3:duration=4:sample_rate=44100", "-af", "apad=pad_dur=16", "-c:a", "flac", at("padded.flac"))
	rewrite(t, at("genuine.flac"), at("corrupt.flac"), func(b []byte) []byte {
		copy(b[len(b)/2:], make([]byte, 4000))
		return b
	})
	// STREAMINFO starts at byte 8 and its MD5 at byte 18 of it.
	rewrite(t, at("genuine.flac"), at("mismatch.flac"), func(b []byte) []byte {
		b[26] ^= 0xff
		return b
	})

	tool := mediatool.New(nil, 1)
	measurer := audiofacts.Measurer{Meter: tool, FS: fsx.NewOS()}
	genuine := verdict{Origin: audiotruth.OriginNone, MD5: audiotruth.MD5OK}
	for name, want := range map[string]verdict{
		"genuine.flac":   genuine,
		"hires.flac":     genuine,
		"fake.flac":      {Origin: audiotruth.OriginSuspect, MD5: audiotruth.MD5OK},
		"fake192.flac":   {Origin: audiotruth.OriginSuspect, MD5: audiotruth.MD5OK},
		"truncated.flac": {Truncated: true, Corrupt: true, Origin: audiotruth.OriginNone, MD5: audiotruth.MD5Mismatch},
		"padded.flac":    {Silent: true, Origin: audiotruth.OriginNone, MD5: audiotruth.MD5OK},
		"corrupt.flac":   {Corrupt: true, Origin: audiotruth.OriginNone, MD5: audiotruth.MD5Mismatch},
		"mismatch.flac":  {Origin: audiotruth.OriginNone, MD5: audiotruth.MD5Mismatch},
	} {
		probes, err := tool.ReadTags(t.Context(), []string{at(name)})
		if err != nil || probes[0].Err != nil {
			t.Fatalf("%s: probe: %v %v", name, err, probes[0].Err)
		}
		facts, err := measurer.Measure(t.Context(), at(name), probes[0].Measured)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		got := verdict{Truncated: facts.Truncated(), Silent: facts.SilencePadded(), Corrupt: facts.Corrupt(), Origin: facts.LossyOrigin, MD5: facts.FlacMD5}
		if got != want {
			t.Errorf("%s = %+v, want %+v (decoded %d of %d ms, silence %d, errors %d, slices %+v)", name, got, want,
				facts.DecodedMs, facts.ContainerMs, facts.SilenceMs, facts.DecodeErrors, facts.Slices)
		}
	}
}
