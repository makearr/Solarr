package mediatool

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"math"
	"strconv"

	"github.com/corona10/goimagehash"
	"golang.org/x/image/bmp"
)

// Stash's videophash geometry: a 5 x 5 sprite of frames 160 pixels wide (documentation/reference/adult.md, "Stash phash").
const (
	stashSpriteColumns = 5
	stashSpriteRows    = 5
	stashFrameWidth    = 160
)

// ErrNoDuration is a video whose container states no length: Stash cannot place its frames, so neither can this.
var ErrNoDuration = errors.New("mediatool: no container duration")

// StashPhash is the PHASH stash-box servers list for a video, computed as Stash computes it so equal files hash equal.
func (s *Subprocess) StashPhash(ctx context.Context, path string) (uint64, error) {
	seconds, err := s.containerSeconds(ctx, path)
	if err != nil {
		return 0, err
	}
	frames := make([]image.Image, 0, stashSpriteColumns*stashSpriteRows)
	slowSeek := false
	for _, at := range StashFrameTimes(seconds) {
		frame, err := s.stashFrame(ctx, path, at, slowSeek)
		// Stash retries a failed fast seek once as an accurate one and keeps accurate seeking for the rest.
		if err != nil && !slowSeek {
			slowSeek = true
			frame, err = s.stashFrame(ctx, path, at, slowSeek)
		}
		if err != nil {
			return 0, err
		}
		frames = append(frames, frame)
	}
	return StashSpriteHash(frames)
}

// StashFrameTimes are the 25 moments Stash reads, from 5 to 95 percent of the length rounded to hundredths.
func StashFrameTimes(seconds float64) []float64 {
	count := stashSpriteColumns * stashSpriteRows
	offset := 0.05 * seconds
	step := (0.9 * seconds) / float64(count)
	times := make([]float64, count)
	for i := range times {
		times[i] = offset + float64(i)*step
	}
	return times
}

// StashSpriteHash lays the frames out as Stash's sprite and takes goimagehash's PerceptionHash of it.
func StashSpriteHash(frames []image.Image) (uint64, error) {
	if len(frames) == 0 {
		return 0, ErrNoFrames
	}
	size := frames[0].Bounds().Size()
	sprite := image.NewNRGBA(image.Rect(0, 0, size.X*stashSpriteColumns, size.Y*stashSpriteRows))
	for index, frame := range frames {
		at := image.Pt(size.X*(index%stashSpriteColumns), size.Y*(index/stashSpriteRows))
		draw.Draw(sprite, image.Rectangle{Min: at, Max: at.Add(frame.Bounds().Size())}, frame, frame.Bounds().Min, draw.Src)
	}
	hash, err := goimagehash.PerceptionHash(sprite)
	if err != nil {
		return 0, fmt.Errorf("mediatool: stash phash: %w", err)
	}
	return hash.GetHash(), nil
}

// containerSeconds is ffprobe's format duration rounded to hundredths, the length Stash stores and samples from.
func (s *Subprocess) containerSeconds(ctx context.Context, path string) (float64, error) {
	bounded, cancel := context.WithTimeout(ctx, perFileTimeout)
	defer cancel()
	output, err := s.runner.Run(bounded, ffprobeBinary,
		"-v", "error", "-protocol_whitelist", "file", "-print_format", "json", "-show_entries", "format=duration", path)
	if err != nil {
		return 0, fmt.Errorf("mediatool: duration %s: %w", path, err)
	}
	var decoded struct {
		Format struct {
			Duration string `json:"duration"`
		} `json:"format"`
	}
	if err := json.Unmarshal(output, &decoded); err != nil {
		return 0, fmt.Errorf("mediatool: duration %s: %w", path, err)
	}
	seconds, _ := strconv.ParseFloat(decoded.Format.Duration, 64)
	seconds = math.Round(seconds*100) / 100
	if seconds <= 0 || math.IsNaN(seconds) || math.IsInf(seconds, 0) {
		return 0, ErrNoDuration
	}
	return seconds, nil
}

// stashFrame is Stash's screenshot command: one frame at at, 160 wide, as a BMP; the seek string is Go's %v of the float,
// as Stash formats it, so both pick the same frame.
func (s *Subprocess) stashFrame(ctx context.Context, path string, at float64, slowSeek bool) (image.Image, error) {
	bounded, cancel := context.WithTimeout(ctx, perFileTimeout)
	defer cancel()
	seek := []string{"-ss", fmt.Sprint(at)}
	args := []string{"-v", "error", "-y", "-protocol_whitelist", "file"}
	if !slowSeek {
		args = append(args, seek...)
	}
	args = append(args, "-i", path)
	if slowSeek {
		args = append(args, seek...)
	}
	args = append(args, "-frames:v", "1", "-vf", fmt.Sprintf("scale=%d:-2", stashFrameWidth), "-c:v", "bmp", "-f", "rawvideo", "-")
	output, err := s.runner.Run(bounded, ffmpegBinary, args...)
	if err != nil {
		return nil, fmt.Errorf("mediatool: frame %s at %v: %w", path, at, err)
	}
	frame, err := bmp.Decode(bytes.NewReader(output))
	if err != nil {
		return nil, fmt.Errorf("mediatool: frame %s at %v: %w", path, at, err)
	}
	return frame, nil
}
