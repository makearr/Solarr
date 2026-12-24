package mediatool

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// DecodeReport is what a full decode of a file's first audio stream found.
type DecodeReport struct {
	// Samples per channel that came out, and the silence among them.
	Samples int64
	Silence time.Duration
	// Errors are the decoder's complaints.
	Errors int64
}

// Band is a part of the spectrum whose mean level is measured.
type Band int

// The two bands of the lossy origin test.
const (
	// BandMid is 13 to 15.5 kHz.
	BandMid Band = iota
	// BandTop is 17.5 to 19 kHz, above the cut of a 128 kbps encoder and below that of a better one.
	BandTop
)

// AudioMeter measures what an audio file's samples hold. Subprocess implements it.
type AudioMeter interface {
	DecodeAudio(ctx context.Context, path string) (DecodeReport, error)
	// MeanVolume is the mean level in dB of a band over a slice; downsample brings a file above 48 kHz to 44.1 first.
	MeanVolume(ctx context.Context, path string, start, seconds float64, band Band, downsample bool) (float64, error)
	// PCMMD5 hashes the decoded samples at a bit depth, as a FLAC's STREAMINFO does.
	PCMMD5(ctx context.Context, path string, bitDepth int) (string, error)
}

// decodeTimeout bounds a full decode, bandTimeout one slice of one.
const (
	decodeTimeout = 10 * time.Minute
	bandTimeout   = 2 * time.Minute
)

// ErrUnreadableStorage reports a decode that met the disk or the share failing, which says nothing about the file.
var ErrUnreadableStorage = errors.New("mediatool: the storage could not be read")

// storageFailures are what ffmpeg prints when the file system, not the file, is at fault.
var storageFailures = []string{
	"input/output error", "stale file handle", "stale nfs file handle", "transport endpoint is not connected",
	"connection timed out", "host is down", "no such file or directory", "permission denied", "resource temporarily unavailable",
}

// stderrRunner is what a runner adds for tools that report on standard error.
type stderrRunner interface {
	RunStderr(ctx context.Context, name string, args ...string) ([]byte, error)
}

func (s *Subprocess) measure(ctx context.Context, timeout time.Duration, args ...string) ([]byte, error) {
	if err := s.runner.Lookup(ffmpegBinary); err != nil {
		return nil, err
	}
	runner, ok := s.runner.(stderrRunner)
	if !ok {
		return nil, fmt.Errorf("%w: a runner that reads standard error", ErrToolMissing)
	}
	select {
	case s.slots <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-s.slots }()
	bounded, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	output, err := runner.RunStderr(bounded, ffmpegBinary, args...)
	if bounded.Err() != nil {
		return nil, fmt.Errorf("mediatool: measure: %w", bounded.Err())
	}
	// Only ffmpeg's own complaints: the info lines print the file's tags, which may say anything.
	for line := range strings.Lines(string(output)) {
		if !complaint(line) {
			continue
		}
		lower := strings.ToLower(line)
		for _, failure := range storageFailures {
			if strings.Contains(lower, failure) {
				return nil, fmt.Errorf("%w: %s", ErrUnreadableStorage, failure)
			}
		}
	}
	return output, err
}

// complaint says a "level+" line is an error or worse.
func complaint(line string) bool {
	at := max(strings.Index(line, "[error]"), strings.Index(line, "[fatal]"))
	info := strings.Index(line, "[info]")
	return at >= 0 && (info < 0 || at < info)
}

// DecodeAudio decodes the whole first audio stream once, counting samples, silence of 2 s or more below -50 dB and errors.
func (s *Subprocess) DecodeAudio(ctx context.Context, path string) (DecodeReport, error) {
	output, err := s.measure(ctx, decodeTimeout,
		"-hide_banner", "-nostats", "-v", "level+info", "-protocol_whitelist", "file", "-i", path, "-map", "0:a:0",
		"-af", "silencedetect=n=-50dB:d=2,astats=measure_perchannel=none:measure_overall=Number_of_samples", "-f", "null", "-")
	report, counted := parseDecode(output)
	// ffmpeg exits non-zero on a file it only partly decoded: what it counted stands. With no count nothing was measured.
	if !counted {
		if err == nil {
			err = errors.New("no sample count")
		}
		return DecodeReport{}, fmt.Errorf("mediatool: decode %s: %w", path, err)
	}
	return report, nil
}

// decodingStarts is the line ffmpeg prints between opening its input and decoding it.
const decodingStarts = "[info] Stream mapping:"

func parseDecode(output []byte) (DecodeReport, bool) {
	var report DecodeReport
	counted, decoding := false, false
	lines := bufio.NewScanner(bytes.NewReader(output))
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		line := lines.Text()
		// What is printed while the file is opened is about headers, tags and cover pictures; a damaged frame is met again here.
		decoding = decoding || line == decodingStarts
		if value, found := after(line, "Number of samples: "); found {
			if samples, err := strconv.ParseInt(value, 10, 64); err == nil {
				report.Samples, counted = samples, true
			}
		}
		if value, found := after(line, "silence_duration: "); found {
			if seconds, err := strconv.ParseFloat(value, 64); err == nil {
				report.Silence += durationFromSeconds(seconds)
			}
		}
		// The muxer's complaints are about the null output, not the file.
		if decoding && complaint(line) && !strings.HasPrefix(line, "[null ") && !strings.HasPrefix(line, "[out#") {
			report.Errors++
		}
	}
	return report, counted
}

// after is the first field following a marker.
func after(line, marker string) (string, bool) {
	_, rest, found := strings.Cut(line, marker)
	if !found {
		return "", false
	}
	fields := strings.Fields(rest)
	if len(fields) == 0 {
		return "", false
	}
	return fields[0], true
}

// silentDB stands for a band with nothing in it.
const silentDB = -200.0

// MeanVolume measures one band of one slice. The filter is linear-phase and in floating point: a gentle one lets loud
// treble below the cut leak into the band above it, and hides the wall.
func (s *Subprocess) MeanVolume(ctx context.Context, path string, start, seconds float64, band Band, downsample bool) (float64, error) {
	low, high := 17500, 19000
	if band == BandMid {
		low, high = 13000, 15500
	}
	filters := fmt.Sprintf("aformat=sample_fmts=fltp,firequalizer=gain='if(between(f,%d,%d),0,-150)':delay=0.02", low, high)
	if downsample {
		filters = "aresample=44100," + filters
	}
	output, err := s.measure(ctx, bandTimeout,
		"-hide_banner", "-nostats", "-v", "level+info", "-protocol_whitelist", "file",
		"-ss", strconv.FormatFloat(start, 'f', 1, 64), "-t", strconv.FormatFloat(seconds, 'f', 1, 64), "-i", path,
		"-map", "0:a:0", "-af", filters+",astats=measure_perchannel=none:measure_overall=RMS_level", "-f", "null", "-")
	if err != nil {
		return 0, fmt.Errorf("mediatool: volume of %s: %w", path, err)
	}
	value, found := after(string(output), "RMS level dB: ")
	if !found {
		return 0, fmt.Errorf("mediatool: volume of %s: none reported", path)
	}
	level, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return 0, fmt.Errorf("mediatool: volume of %s: %w", path, err)
	}
	// Digital silence is minus infinity, which JSON cannot hold.
	return max(level, silentDB), nil
}

// pcmFormats are the raw formats whose bytes a FLAC's STREAMINFO MD5 is taken over; other depths are not comparable.
var pcmFormats = map[int]string{8: "pcm_s8", 16: "pcm_s16le", 24: "pcm_s24le", 32: "pcm_s32le"}

// PCMMD5 hashes the decoded samples of the first audio stream at the file's bit depth.
func (s *Subprocess) PCMMD5(ctx context.Context, path string, bitDepth int) (string, error) {
	codec, known := pcmFormats[bitDepth]
	if !known {
		return "", fmt.Errorf("mediatool: md5 of %s: %d bit samples are not comparable", path, bitDepth)
	}
	if err := s.runner.Lookup(ffmpegBinary); err != nil {
		return "", err
	}
	select {
	case s.slots <- struct{}{}:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	defer func() { <-s.slots }()
	bounded, cancel := context.WithTimeout(ctx, decodeTimeout)
	defer cancel()
	output, err := s.runner.Run(bounded, ffmpegBinary,
		"-v", "error", "-protocol_whitelist", "file", "-i", path, "-map", "0:a:0", "-c:a", codec, "-f", "md5", "-")
	if err != nil {
		return "", fmt.Errorf("mediatool: md5 of %s: %w", path, err)
	}
	sum, found := strings.CutPrefix(strings.TrimSpace(string(output)), "MD5=")
	if !found || sum == "" {
		return "", fmt.Errorf("mediatool: md5 of %s: unexpected output", path)
	}
	return sum, nil
}
