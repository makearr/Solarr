package subtitlesync

import (
	"reflect"
	"testing"
)

const srt = "1\n00:00:01,000 --> 00:00:03,500\nHello\n\n2\n00:01:02,250 --> 00:01:04,000\nWorld\n"

func TestCues_ReadSRTWebVTTAndASS(t *testing.T) {
	got := Cues([]byte(srt + "\nWEBVTT\n\n01:02.000 --> 01:03.500\nx\n\nDialogue: 0,0:00:05.10,0:00:07.00,Default,,0,0,0,,hi\n"))
	want := []Cue{{1000, 3500}, {62250, 64000}, {62000, 63500}, {5100, 7000}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("cues = %v, want %v", got, want)
	}
}

func TestShift_MovesEveryTimestampAndKeepsTheSeparator(t *testing.T) {
	if got := string(Shift([]byte(srt), -1500)); got != "1\n00:00:00,000 --> 00:00:02,000\nHello\n\n2\n00:01:00,750 --> 00:01:02,500\nWorld\n" {
		t.Errorf("srt = %q", got)
	}
	if got := string(Shift([]byte("Dialogue: 0,0:00:05.10,0:00:07.00,Default,,0,0,0,,hi\n"), 2000)); got != "Dialogue: 0,0:00:07.10,0:00:09.00,Default,,0,0,0,,hi\n" {
		t.Errorf("ass = %q", got)
	}
	if got := string(Shift([]byte("WEBVTT\n\n00:01.000 --> 00:02.000\nx\n"), 500)); got != "WEBVTT\n\n00:00:01.500 --> 00:00:02.500\nx\n" {
		t.Errorf("vtt = %q", got)
	}
}

// speechAt lays out a clip of 10 minutes where speech runs at the given spans (ms), in frames.
func speechAt(spans [][2]int64, frames int) []bool {
	speech := make([]bool, frames)
	for _, span := range spans {
		for frame := span[0] / FrameMs; frame < span[1]/FrameMs && frame < int64(frames); frame++ {
			speech[frame] = true
		}
	}
	return speech
}

func irregularCues(shift int64) ([]Cue, [][2]int64) {
	var cues []Cue
	var spans [][2]int64
	at := int64(5000)
	for index := range 60 {
		length := int64(1500 + (index*37)%2000)
		spans = append(spans, [2]int64{at, at + length})
		cues = append(cues, Cue{StartMs: at + shift, EndMs: at + length + shift})
		at += length + int64(800+(index*91)%3000)
	}
	return cues, spans
}

func TestMeasure_FindsTheShiftAndLeavesAnAlignedSubtitleAlone(t *testing.T) {
	late, spans := irregularCues(4200)
	speech := speechAt(spans, 40000)
	got, ok := Measure(late, speech, 0, 30000)
	if !ok || got.Aligned || got.OffsetMs != -4200 || got.Confidence < 0.95 {
		t.Errorf("late subtitle = %+v (ok %v), want a shift of -4200", got, ok)
	}
	exact, _ := irregularCues(0)
	got, ok = Measure(exact, speech, 0, 30000)
	if !ok || !got.Aligned || got.OffsetMs != 0 {
		t.Errorf("aligned subtitle = %+v (ok %v)", got, ok)
	}
	if _, ok := Measure([]Cue{{StartMs: 0, EndMs: 200}}, speech, 0, 30000); ok {
		t.Error("a few frames of cue are too few to measure")
	}
}

func TestSpeech_MarksLoudFramesAboveTheFloor(t *testing.T) {
	samples := make([]int16, SampleRate*2)
	for index := SampleRate; index < SampleRate+SampleRate/2; index++ {
		samples[index] = int16(8000 * (index%2*2 - 1))
	}
	speech := Speech(samples)
	loud := 0
	for index, on := range speech {
		if on {
			loud++
			if index < 1000/FrameMs {
				t.Fatalf("frame %d is marked before the loud part", index)
			}
		}
	}
	if loud != 25 {
		t.Errorf("%d loud frames, want 25", loud)
	}
}
