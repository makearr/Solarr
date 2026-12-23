package transcode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Loudness is what loudnorm's first pass measured of one audio stream.
type Loudness struct {
	InputI, InputTP, InputLRA, InputThresh, TargetOffset float64
}

// ParseLoudnorm reads the JSON block loudnorm prints at the end of a measuring pass.
func ParseLoudnorm(stderr string) (Loudness, error) {
	end := strings.LastIndex(stderr, "}")
	start := strings.LastIndex(stderr[:max(end, 0)], "{")
	if start < 0 || end < start {
		return Loudness{}, errors.New("transcode: loudnorm printed no measurements")
	}
	var raw map[string]string
	if err := json.Unmarshal([]byte(stderr[start:end+1]), &raw); err != nil {
		return Loudness{}, fmt.Errorf("transcode: read loudnorm's measurements: %w", err)
	}
	number := func(key string) (float64, error) {
		value, err := strconv.ParseFloat(strings.TrimSpace(raw[key]), 64)
		if err != nil {
			return 0, fmt.Errorf("transcode: loudnorm's %s is %q", key, raw[key])
		}
		return value, nil
	}
	var measured Loudness
	var err error
	for key, into := range map[string]*float64{
		"input_i": &measured.InputI, "input_tp": &measured.InputTP, "input_lra": &measured.InputLRA,
		"input_thresh": &measured.InputThresh, "target_offset": &measured.TargetOffset,
	} {
		if *into, err = number(key); err != nil {
			return Loudness{}, err
		}
	}
	return measured, nil
}

var loudnormTargets = regexp.MustCompile(`([ITLRPA]+)=(-?[0-9.]+)`)

// Linear is the second pass: the targets with the measured values and linear gain, one amount for the whole track.
// false when linear gain cannot reach them (range too wide, or the peak would pass the ceiling): use the dynamic pass.
func (l Loudness) Linear(expression string) (string, bool) {
	targets := map[string]float64{}
	for _, match := range loudnormTargets.FindAllStringSubmatch(expression, -1) {
		if value, err := strconv.ParseFloat(match[2], 64); err == nil {
			targets[match[1]] = value
		}
	}
	targetI, hasI := targets["I"]
	peak, hasTP := targets["TP"]
	rangeLU, hasLRA := targets["LRA"]
	if !strings.HasPrefix(expression, "loudnorm=") || !hasI || !hasTP || !hasLRA {
		return "", false
	}
	if l.InputLRA > rangeLU || l.InputTP+(targetI-l.InputI) > peak {
		return "", false
	}
	return fmt.Sprintf("%s:measured_I=%s:measured_LRA=%s:measured_TP=%s:measured_thresh=%s:offset=%s:linear=true",
		expression, trimNumber(l.InputI), trimNumber(l.InputLRA), trimNumber(l.InputTP), trimNumber(l.InputThresh), trimNumber(l.TargetOffset)), true
}

func trimNumber(value float64) string { return strconv.FormatFloat(value, 'f', 2, 64) }

// stderrRunner is a Runner that can also answer what a command wrote to standard error.
type stderrRunner interface {
	RunStderr(ctx context.Context, name string, args ...string) ([]byte, error)
}

// MeasureLoudness runs loudnorm's first pass over one audio stream and reads its measurements; expression is the
// single-pass loudnorm expression whose targets the pass measures against.
func (s *Service) MeasureLoudness(ctx context.Context, path string, stream int, expression string) (Loudness, error) {
	runner, able := s.runner.(stderrRunner)
	if !able {
		return Loudness{}, errors.New("transcode: this runner cannot read ffmpeg's measurements")
	}
	output, err := runner.RunStderr(ctx, ffmpeg, "-hide_banner", "-nostdin", "-loglevel", "info", "-protocol_whitelist", "file", "-i", path,
		"-map", "0:"+strconv.Itoa(stream), "-vn", "-sn", "-dn", "-af", expression+":print_format=json", "-f", "null", "-")
	if err != nil {
		return Loudness{}, err
	}
	return ParseLoudnorm(string(output))
}
