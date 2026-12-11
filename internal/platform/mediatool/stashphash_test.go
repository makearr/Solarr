package mediatool

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"slices"
	"strconv"
	"testing"

	"golang.org/x/image/bmp"
)

// stashRunner answers ffprobe with duration and each ffmpeg frame request with a BMP whose shade is the frame's index
// among want; fastFails makes the fast seek at that moment produce nothing, as a broken index does.
type stashRunner struct {
	duration  string
	want      []float64
	fastFails float64
	calls     [][]string
}

func (*stashRunner) Lookup(string) error { return nil }

func (r *stashRunner) RunInput(ctx context.Context, _ []byte, name string, args ...string) ([]byte, error) {
	return r.Run(ctx, name, args...)
}

func (r *stashRunner) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	r.calls = append(r.calls, append([]string{name}, args...))
	if name == ffprobeBinary {
		return []byte(`{"format":{"duration":"` + r.duration + `"}}`), nil
	}
	seekAt := slices.Index(args, "-ss")
	at, err := strconv.ParseFloat(args[seekAt+1], 64)
	if err != nil {
		return nil, err
	}
	slow := seekAt > slices.Index(args, "-i")
	if at == r.fastFails && !slow {
		return nil, nil
	}
	index := slices.Index(r.want, at)
	if index < 0 {
		return nil, errors.New("asked a moment Stash does not read")
	}
	var encoded bytes.Buffer
	if err := bmp.Encode(&encoded, shadedFrame(index)); err != nil {
		return nil, err
	}
	return encoded.Bytes(), nil
}

// shadedFrame is a 160 x 90 picture: a gradient whose direction and brightness change with index.
func shadedFrame(index int) image.Image {
	frame := image.NewRGBA(image.Rect(0, 0, 160, 90))
	for y := range 90 {
		for x := range 160 {
			shade := uint8((x*index + y*(25-index)) % 256)
			frame.SetRGBA(x, y, color.RGBA{R: shade, G: 255 - shade, B: uint8(index * 10), A: 255})
		}
	}
	return frame
}

func TestStashFrameTimesSpanFiveToNinetyFivePercent(t *testing.T) {
	times := StashFrameTimes(100)
	if len(times) != 25 || times[0] != 5 || times[1] != 8.6 || times[24] != 5+24*3.6 {
		t.Errorf("times = %v, want 25 moments from 5 s, 3.6 s apart", times)
	}
}

// The value is pinned: a change in the sprite's layout or the hash changes it, and Stash's servers would no longer match.
func TestStashSpriteHashIsPinned(t *testing.T) {
	frames := make([]image.Image, 25)
	for index := range frames {
		frames[index] = shadedFrame(index)
	}
	hash, err := StashSpriteHash(frames)
	if err != nil {
		t.Fatal(err)
	}
	if hash != pinnedSpriteHash {
		t.Errorf("hash = %016x, want %016x", hash, pinnedSpriteHash)
	}
}

const pinnedSpriteHash uint64 = 0xa178f070fad54af0

func TestStashPhashRunsStashsScreenshotCommand(t *testing.T) {
	runner := &stashRunner{duration: "100.004", want: StashFrameTimes(100)}
	hash, err := New(runner, 1).StashPhash(t.Context(), "/lib/a.mp4")
	if err != nil {
		t.Fatal(err)
	}
	if hash != pinnedSpriteHash {
		t.Errorf("hash = %016x, want the sprite's %016x", hash, pinnedSpriteHash)
	}
	if len(runner.calls) != 26 {
		t.Fatalf("calls = %d, want ffprobe and 25 frames", len(runner.calls))
	}
	want := []string{"ffmpeg", "-v", "error", "-y", "-protocol_whitelist", "file", "-ss", "8.6", "-i", "/lib/a.mp4",
		"-frames:v", "1", "-vf", "scale=160:-2", "-c:v", "bmp", "-f", "rawvideo", "-"}
	if !slices.Equal(runner.calls[2], want) {
		t.Errorf("second frame = %q, want %q", runner.calls[2], want)
	}
}

func TestStashPhashSeeksAccuratelyAfterAFastSeekFails(t *testing.T) {
	times := StashFrameTimes(100)
	runner := &stashRunner{duration: "100", want: times, fastFails: times[3]}
	hash, err := New(runner, 1).StashPhash(t.Context(), "/lib/a.mp4")
	if err != nil {
		t.Fatal(err)
	}
	if hash != pinnedSpriteHash {
		t.Errorf("hash = %016x, want %016x", hash, pinnedSpriteHash)
	}
	var slow []string
	for _, call := range runner.calls[1:] {
		if slices.Index(call, "-ss") > slices.Index(call, "-i") {
			slow = append(slow, call[slices.Index(call, "-ss")+1])
		}
	}
	if len(runner.calls) != 27 || len(slow) != 22 || slow[0] != "15.8" {
		t.Errorf("calls = %d, accurate seeks = %v; want the failed moment again and every later one accurate", len(runner.calls), slow)
	}
}

func TestStashPhashNeedsTheContainersLength(t *testing.T) {
	for _, duration := range []string{"N/A", "0", "0.004"} {
		runner := &stashRunner{duration: duration}
		if _, err := New(runner, 1).StashPhash(t.Context(), "/lib/a.mp4"); !errors.Is(err, ErrNoDuration) || len(runner.calls) != 1 {
			t.Errorf("%s: err = %v after %d calls, want ErrNoDuration before any frame", duration, err, len(runner.calls))
		}
	}
}
