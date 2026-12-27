package transcode

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
)

// Crop is a part of a picture, in its pixels.
type Crop struct {
	Width  int `json:"width"`
	Height int `json:"height"`
	X      int `json:"x"`
	Y      int `json:"y"`
}

func (c Crop) expression() string {
	return fmt.Sprintf("crop=%d:%d:%d:%d", c.Width, c.Height, c.X, c.Y)
}

// The black bar search: places looked at, frames at each, and the least share of a side that counts as bars.
const (
	cropPlaces   = 8
	cropFrames   = 48
	cropLeastPct = 3
)

var cropLine = regexp.MustCompile(`crop=(-?\d+):(-?\d+):(-?\d+):(-?\d+)`)

// parseCrop reads the last crop cropdetect printed; false when it saw only black.
func parseCrop(output string) (Crop, bool) {
	matches := cropLine.FindAllStringSubmatch(output, -1)
	if len(matches) == 0 {
		return Crop{}, false
	}
	var numbers [4]int
	for index := range numbers {
		numbers[index], _ = strconv.Atoi(matches[len(matches)-1][index+1])
	}
	found := Crop{Width: numbers[0], Height: numbers[1], X: numbers[2], Y: numbers[3]}
	return found, found.Width > 0 && found.Height > 0 && found.X >= 0 && found.Y >= 0
}

// union is the smallest part that holds both.
func (c Crop) union(other Crop) Crop {
	left, top := min(c.X, other.X), min(c.Y, other.Y)
	right, bottom := max(c.X+c.Width, other.X+other.Width), max(c.Y+c.Height, other.Y+other.Height)
	return Crop{Width: right - left, Height: bottom - top, X: left, Y: top}
}

// worthwhile says the crop takes real bars off and leaves at least half of each side; anything else is a dark scene.
func (c Crop) worthwhile(width, height int) bool {
	cut := func(side, whole int) bool { return (whole-side)*100 >= whole*cropLeastPct }
	return c.Width*2 >= width && c.Height*2 >= height && c.X+c.Width <= width && c.Y+c.Height <= height && (cut(c.Width, width) || cut(c.Height, height))
}

// DetectBlackBars looks at short pieces spread over the file and answers the picture inside bars that are there in all
// of them; nil means no bars. A film that changes shape keeps the largest shape it shows.
func (s *Service) DetectBlackBars(ctx context.Context, path string, stream Stream, durationSeconds float64) (*Crop, error) {
	runner, able := s.runner.(stderrRunner)
	if !able || stream.Width <= 0 || stream.Height <= 0 {
		return nil, nil
	}
	var whole *Crop
	for place := 1; place <= cropPlaces; place++ {
		start := strconv.FormatFloat(durationSeconds*float64(place)/(cropPlaces+1), 'f', 1, 64)
		output, err := runner.RunStderr(ctx, ffmpeg, "-hide_banner", "-nostdin", "-loglevel", "info", "-ss", start, "-protocol_whitelist", "file", "-i", path,
			"-map", "0:"+strconv.Itoa(stream.Index), "-frames:v", strconv.Itoa(cropFrames), "-vf", "cropdetect=round=2:skip=0", "-f", "null", "-")
		if err != nil {
			return nil, err
		}
		found, seen := parseCrop(string(output))
		if !seen {
			continue
		}
		if whole != nil {
			found = whole.union(found)
		}
		whole = &found
		if !whole.worthwhile(stream.Width, stream.Height) && whole.Width*2 >= stream.Width && whole.Height*2 >= stream.Height {
			return nil, nil
		}
	}
	if whole == nil || !whole.worthwhile(stream.Width, stream.Height) {
		return nil, nil
	}
	return whole, nil
}
