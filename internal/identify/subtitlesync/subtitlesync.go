// Package subtitlesync measures how far a subtitle is from the speech of its video and shifts it back: the cue times are
// laid over a voice-activity track of the audio and slid until they overlap most. Pure over bytes and samples.
package subtitlesync

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
)

// FrameMs is the resolution of the activity tracks.
const FrameMs = 20

// SampleRate is the rate the audio is decoded to before it is read here.
const SampleRate = 8000

// Cue is the span of time one subtitle line is shown, in milliseconds.
type Cue struct{ StartMs, EndMs int64 }

var (
	// arrowLine is an SRT or WebVTT timing line; the hours are optional in WebVTT.
	arrowLine = regexp.MustCompile(`(?m)^(\s*)(?:(\d+):)?(\d{1,2}):(\d{2})[,.](\d{3})(\s*-->\s*)(?:(\d+):)?(\d{1,2}):(\d{2})[,.](\d{3})`)
	// assLine is the start and end of an ASS or SSA dialogue line.
	assLine = regexp.MustCompile(`(?m)^(Dialogue:\s*[^,]*,)(\d+):(\d{2}):(\d{2})\.(\d{2}),(\d+):(\d{2}):(\d{2})\.(\d{2}),`)
)

func atoi(text string) int64 {
	value, _ := strconv.ParseInt(text, 10, 64)
	return value
}

func clock(hours, minutes, seconds, millis string) int64 {
	return ((atoi(hours)*60+atoi(minutes))*60+atoi(seconds))*1000 + atoi(millis)
}

// Cues reads the timing of an SRT, WebVTT or ASS subtitle; text of any other format has none.
func Cues(data []byte) []Cue {
	var cues []Cue
	for _, m := range arrowLine.FindAllSubmatch(data, -1) {
		cues = append(cues, Cue{StartMs: clock(string(m[2]), string(m[3]), string(m[4]), string(m[5])), EndMs: clock(string(m[7]), string(m[8]), string(m[9]), string(m[10]))})
	}
	for _, m := range assLine.FindAllSubmatch(data, -1) {
		cues = append(cues, Cue{StartMs: clock(string(m[2]), string(m[3]), string(m[4]), string(m[5])+"0"), EndMs: clock(string(m[6]), string(m[7]), string(m[8]), string(m[9])+"0")})
	}
	return cues
}

// Shift moves every cue by offsetMs (negative: earlier), never before zero.
func Shift(data []byte, offsetMs int64) []byte {
	moved := arrowLine.ReplaceAllFunc(data, func(line []byte) []byte {
		m := arrowLine.FindSubmatch(line)
		start := max(0, clock(string(m[2]), string(m[3]), string(m[4]), string(m[5]))+offsetMs)
		end := max(0, clock(string(m[7]), string(m[8]), string(m[9]), string(m[10]))+offsetMs)
		separator := string(m[0][len(m[1])+len(m[2]):])
		comma := "."
		if slices.Contains([]byte(separator), ',') {
			comma = ","
		}
		return []byte(string(m[1]) + stamp(start, comma) + string(m[6]) + stamp(end, comma))
	})
	return assLine.ReplaceAllFunc(moved, func(line []byte) []byte {
		m := assLine.FindSubmatch(line)
		start := max(0, clock(string(m[2]), string(m[3]), string(m[4]), string(m[5])+"0")+offsetMs)
		end := max(0, clock(string(m[6]), string(m[7]), string(m[8]), string(m[9])+"0")+offsetMs)
		return []byte(string(m[1]) + assStamp(start) + "," + assStamp(end) + ",")
	})
}

func stamp(ms int64, comma string) string {
	return fmt.Sprintf("%02d:%02d:%02d%s%03d", ms/3600000, ms/60000%60, ms/1000%60, comma, ms%1000)
}

func assStamp(ms int64) string {
	return fmt.Sprintf("%d:%02d:%02d.%02d", ms/3600000, ms/60000%60, ms/1000%60, ms%1000/10)
}

// Speech marks each FrameMs of mono 16-bit audio as speech or not: a frame whose energy stands well above the quiet floor of the clip.
func Speech(samples []int16) []bool {
	perFrame := SampleRate * FrameMs / 1000
	energy := make([]float64, 0, len(samples)/perFrame)
	for start := 0; start+perFrame <= len(samples); start += perFrame {
		var sum float64
		for _, sample := range samples[start : start+perFrame] {
			sum += float64(sample) * float64(sample)
		}
		energy = append(energy, sum/float64(perFrame))
	}
	if len(energy) == 0 {
		return nil
	}
	sorted := slices.Clone(energy)
	slices.Sort(sorted)
	floor := sorted[len(sorted)/10]
	loud := sorted[len(sorted)*9/10]
	threshold := floor + (loud-floor)/8
	speech := make([]bool, len(energy))
	for index, value := range energy {
		speech[index] = value > threshold && loud > floor
	}
	return speech
}

// Result is what a measurement found.
type Result struct {
	// OffsetMs is how far the cues must move to meet the speech; zero when they already do.
	OffsetMs int64
	// Aligned says the subtitle fits at its own timing as well as at the best shift, so nothing is moved.
	Aligned bool
	// Confidence is the share of cue time that overlaps speech at the best shift, 0 to 1.
	Confidence float64
}

// Measure slides the cues over the speech track (which starts at windowStartMs of the video) by up to maxShiftMs each way.
// ok is false when there is too little to compare: too few cues in the window or no speech.
func Measure(cues []Cue, speech []bool, windowStartMs, maxShiftMs int64) (Result, bool) {
	activity := make([]bool, len(speech))
	var cueFrames int
	for _, cue := range cues {
		for frame := max(0, (cue.StartMs-windowStartMs)/FrameMs); frame < min(int64(len(activity)), (cue.EndMs-windowStartMs)/FrameMs); frame++ {
			if !activity[frame] {
				activity[frame] = true
				cueFrames++
			}
		}
	}
	if cueFrames < 50 || len(speech) == 0 {
		return Result{}, false
	}
	span := int(maxShiftMs / FrameMs)
	overlap := func(lag int) int {
		count := 0
		for frame, active := range activity {
			if !active {
				continue
			}
			if at := frame + lag; at >= 0 && at < len(speech) && speech[at] {
				count++
			}
		}
		return count
	}
	best, bestLag := -1, 0
	for lag := -span; lag <= span; lag++ {
		if count := overlap(lag); count > best || (count == best && abs(lag) < abs(bestLag)) {
			best, bestLag = count, lag
		}
	}
	// Cues that fall outside the window after the shift would flatter nobody, so the share is against all of them.
	own := overlap(0)
	result := Result{OffsetMs: int64(bestLag) * FrameMs, Confidence: float64(best) / float64(cueFrames)}
	if float64(own) >= 0.9*float64(best) {
		result.OffsetMs, result.Aligned = 0, true
	}
	return result, true
}

func abs(value int) int {
	if value < 0 {
		return -value
	}
	return value
}
