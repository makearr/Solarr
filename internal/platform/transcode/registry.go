package transcode

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// FilterStream is the kind of stream a filter works on.
type FilterStream string

// The two kinds of stream a filter may work on.
const (
	VideoStream FilterStream = "video"
	AudioStream FilterStream = "audio"
)

// ManualStrength is the level at which a person sets each parameter themselves.
const ManualStrength = "manual"

// FilterParam is one number a person may set when a filter runs at the manual level.
type FilterParam struct {
	Name, Label       string
	Min, Max, Default float64
}

// FilterDef is one filter: where it works, the ffmpeg expression at each level, and the parameters of its manual form.
// With every parameter at its default the manual expression is the medium one.
type FilterDef struct {
	Kind   string
	Stream FilterStream
	Label  string
	Help   string
	// Levels are the expressions at low, medium and strong.
	Levels [3]string
	// Template is the manual expression, each {name} replaced by that parameter's value.
	Template string
	Params   []FilterParam
	// Needs is the ffmpeg filter this one is built on, so the form offers it only where the build has it.
	Needs string
	// Channels, when set, limits an audio filter to sources with one of these channel counts.
	Channels []int
}

// FilterRegistry is every filter a setup may use, the one list the conversion, the form and its detail dialog read.
var FilterRegistry = []FilterDef{
	{Kind: "deflicker", Stream: VideoStream, Label: "Deflicker", Help: "Evens out brightness that pulses from frame to frame.", Needs: "deflicker",
		Levels: [3]string{"deflicker=size=5", "deflicker=size=7", "deflicker=size=10"}, Template: "deflicker=size={size}",
		Params: []FilterParam{{"size", "Frames averaged", 2, 129, 7}}},
	{Kind: "hqdn3d", Stream: VideoStream, Label: "Denoise (hqdn3d)", Help: "Fast denoise; softens grain a little.", Needs: "hqdn3d",
		Levels: [3]string{"hqdn3d=2:1.5:3:2.25", "hqdn3d=4:3:6:4.5", "hqdn3d=8:6:12:9"}, Template: "hqdn3d={luma_spatial}:{chroma_spatial}:{luma_temporal}:{chroma_temporal}",
		Params: []FilterParam{{"luma_spatial", "Luma spatial", 0, 20, 4}, {"chroma_spatial", "Chroma spatial", 0, 20, 3}, {"luma_temporal", "Luma temporal", 0, 20, 6}, {"chroma_temporal", "Chroma temporal", 0, 20, 4.5}}},
	{Kind: "nlmeans", Stream: VideoStream, Label: "Denoise (nlmeans)", Help: "Slow, careful denoise that keeps detail.", Needs: "nlmeans",
		Levels: [3]string{"nlmeans=s=1.5:p=7:r=9", "nlmeans=s=3:p=7:r=11", "nlmeans=s=5:p=7:r=15"}, Template: "nlmeans=s={strength}:p={patch}:r={research}",
		Params: []FilterParam{{"strength", "Strength", 1, 30, 3}, {"patch", "Patch size", 3, 99, 7}, {"research", "Research size", 3, 99, 11}}},
	{Kind: "bm3d", Stream: VideoStream, Label: "Denoise (bm3d)", Help: "The strongest and slowest denoise.", Needs: "bm3d",
		Levels: [3]string{"bm3d=sigma=3:block=8:bstep=4:group=1", "bm3d=sigma=6:block=8:bstep=4:group=1", "bm3d=sigma=10:block=8:bstep=4:group=1"}, Template: "bm3d=sigma={sigma}:block=8:bstep=4:group=1",
		Params: []FilterParam{{"sigma", "Noise level", 0, 99999, 6}}},
	{Kind: "deblock", Stream: VideoStream, Label: "Deblock", Help: "Softens the square blocks of a heavily compressed source.", Needs: "deblock",
		Levels: [3]string{"deblock=filter=weak:block=4", "deblock=filter=strong:block=4", "deblock=filter=strong:block=4:alpha=0.15:beta=0.1"}, Template: "deblock=filter=strong:block={block}",
		Params: []FilterParam{{"block", "Block size", 4, 512, 4}}},
	{Kind: "deband", Stream: VideoStream, Label: "Deband", Help: "Hides the steps in smooth gradients such as skies.", Needs: "deband",
		Levels: [3]string{"deband=1thr=0.01:2thr=0.01:3thr=0.01", "deband=1thr=0.02:2thr=0.02:3thr=0.02", "deband=1thr=0.04:2thr=0.04:3thr=0.04"}, Template: "deband=1thr={threshold}:2thr={threshold}:3thr={threshold}",
		Params: []FilterParam{{"threshold", "Threshold", 0.00003, 0.5, 0.02}}},
	{Kind: "dering", Stream: VideoStream, Label: "Dering", Help: "Softens the ripples around hard edges of a compressed source without blurring the edges themselves (shape-adaptive blur).", Needs: "sab",
		Levels:   [3]string{"sab=luma_radius=0.8:luma_pre_filter_radius=0.8:luma_strength=0.8", "sab=luma_radius=1:luma_pre_filter_radius=1:luma_strength=1", "sab=luma_radius=1.5:luma_pre_filter_radius=1.2:luma_strength=1.8"},
		Template: "sab=luma_radius={radius}:luma_pre_filter_radius={pre_filter}:luma_strength={strength}",
		Params:   []FilterParam{{"radius", "Blur radius", 0.1, 4, 1}, {"pre_filter", "Pre-filter radius", 0.1, 2, 1}, {"strength", "Strength", 0.1, 100, 1}}},
	{Kind: "vibrance", Stream: VideoStream, Label: "Vibrance", Help: "Raises the colour of dull parts and spares the already vivid.", Needs: "vibrance",
		Levels: [3]string{"vibrance=intensity=0.3", "vibrance=intensity=0.6", "vibrance=intensity=1"}, Template: "vibrance=intensity={intensity}",
		Params: []FilterParam{{"intensity", "Intensity", -2, 2, 0.6}}},
	{Kind: "cas", Stream: VideoStream, Label: "Sharpen (cas)", Help: "Adaptive sharpening that leaves flat parts alone.", Needs: "cas",
		Levels: [3]string{"cas=strength=0.3", "cas=strength=0.5", "cas=strength=0.8"}, Template: "cas=strength={strength}",
		Params: []FilterParam{{"strength", "Strength", 0, 1, 0.5}}},
	{Kind: "smartblur", Stream: VideoStream, Label: "Sharpen (smartblur)", Help: "Sharpens by unsharp-masking inside edges only.", Needs: "smartblur",
		Levels: [3]string{"smartblur=lr=1:ls=-0.3", "smartblur=lr=1:ls=-0.6", "smartblur=lr=1:ls=-1.0"}, Template: "smartblur=lr={radius}:ls={strength}",
		Params: []FilterParam{{"radius", "Radius", 0.1, 5, 1}, {"strength", "Strength", -1, 1, -0.6}}},

	{Kind: "declip", Stream: AudioStream, Label: "Declip", Help: "Repairs peaks flattened by recording too loud.", Needs: "adeclip",
		Levels: [3]string{"adeclip", "adeclip", "adeclip"}, Template: "adeclip"},
	{Kind: "afftdn", Stream: AudioStream, Label: "Denoise (afftdn)", Help: "Removes steady hiss and hum.", Needs: "afftdn",
		Levels: [3]string{"afftdn=nr=6", "afftdn=nr=12", "afftdn=nr=20"}, Template: "afftdn=nr={reduction}",
		Params: []FilterParam{{"reduction", "Reduction (dB)", 0.01, 97, 12}}},
	{Kind: "anlmdn", Stream: AudioStream, Label: "Denoise (anlmdn)", Help: "Gentler, slower noise removal that keeps speech clear.", Needs: "anlmdn",
		Levels: [3]string{"anlmdn=s=3", "anlmdn=s=7", "anlmdn=s=12"}, Template: "anlmdn=s={strength}",
		Params: []FilterParam{{"strength", "Strength", 0.00001, 10000, 7}}},
	{Kind: "dialoguenhance", Stream: AudioStream, Label: "Dialogue enhance", Help: "Lifts speech out of the mix; needs a stereo or 3.0 source.", Needs: "dialoguenhance", Channels: []int{2, 3},
		Levels: [3]string{"dialoguenhance=original=0.7:enhance=0.5", "dialoguenhance=original=1:enhance=1", "dialoguenhance=original=1:enhance=2"}, Template: "dialoguenhance=original={original}:enhance={enhance}",
		Params: []FilterParam{{"original", "Original level", 0, 1, 1}, {"enhance", "Enhancement", 0, 3, 1}}},
	{Kind: "compress", Stream: AudioStream, Label: "Compressor", Help: "Narrows the gap between quiet and loud.", Needs: "acompressor",
		Levels:   [3]string{"acompressor=threshold=-18dB:ratio=2:attack=20:release=250", "acompressor=threshold=-18dB:ratio=3:attack=20:release=250", "acompressor=threshold=-24dB:ratio=5:attack=20:release=250"},
		Template: "acompressor=threshold={threshold}dB:ratio={ratio}:attack={attack}:release={release}",
		Params:   []FilterParam{{"threshold", "Threshold (dB)", -60, 0, -18}, {"ratio", "Ratio", 1, 20, 3}, {"attack", "Attack (ms)", 0.01, 2000, 20}, {"release", "Release (ms)", 0.01, 9000, 250}}},
	{Kind: "loudnorm", Stream: AudioStream, Label: "Normalise (loudnorm)", Help: "Brings the whole track to one loudness, measured first.", Needs: "loudnorm",
		Levels: [3]string{"loudnorm=I=-18:TP=-1.5:LRA=14", "loudnorm=I=-16:TP=-1.5:LRA=11", "loudnorm=I=-14:TP=-1.5:LRA=8"}, Template: "loudnorm=I={loudness}:TP={peak}:LRA={range}",
		Params: []FilterParam{{"loudness", "Target loudness (LUFS)", -70, -5, -16}, {"peak", "True peak (dB)", -9, 0, -1.5}, {"range", "Loudness range (LU)", 1, 50, 11}}},
	{Kind: "dynaudnorm", Stream: AudioStream, Label: "Normalise (dynaudnorm)", Help: "Evens out loudness continuously, moment by moment.", Needs: "dynaudnorm",
		Levels: [3]string{"dynaudnorm=f=500:g=15:p=0.9", "dynaudnorm=f=250:g=31:p=0.95", "dynaudnorm=f=150:g=51:p=0.97"}, Template: "dynaudnorm=f={frame}:g={gauss}:p={peak}",
		Params: []FilterParam{{"frame", "Frame length (ms)", 10, 8000, 250}, {"gauss", "Smoothing window", 3, 301, 31}, {"peak", "Peak target", 0, 1, 0.95}}},
	{Kind: "bass", Stream: AudioStream, Label: "Bass", Help: "Lifts or cuts the low end.", Needs: "bass",
		Levels: [3]string{"bass=g=2", "bass=g=4", "bass=g=7"}, Template: "bass=g={gain}",
		Params: []FilterParam{{"gain", "Gain (dB)", -20, 20, 4}}},
	{Kind: "treble", Stream: AudioStream, Label: "Treble", Help: "Lifts or cuts the high end.", Needs: "treble",
		Levels: [3]string{"treble=g=2", "treble=g=4", "treble=g=7"}, Template: "treble=g={gain}",
		Params: []FilterParam{{"gain", "Gain (dB)", -20, 20, 4}}},
}

// LookupFilter finds a filter by kind.
func LookupFilter(kind string) (FilterDef, bool) {
	index := slices.IndexFunc(FilterRegistry, func(def FilterDef) bool { return def.Kind == kind })
	if index < 0 {
		return FilterDef{}, false
	}
	return FilterRegistry[index], true
}

// FilterNeeds are the ffmpeg filters the registry builds on, for the detection of what a build has.
func FilterNeeds() []string {
	var needs []string
	for _, def := range FilterRegistry {
		if def.Needs != "" && !slices.Contains(needs, def.Needs) {
			needs = append(needs, def.Needs)
		}
	}
	return needs
}

// Expression is the ffmpeg expression at a level; manual takes the person's values, a missing one at its default and
// every one held within its range.
func (d FilterDef) Expression(level string, manual map[string]float64) (string, error) {
	switch level {
	case StrengthLow:
		return d.Levels[0], nil
	case "", StrengthMedium:
		return d.Levels[1], nil
	case StrengthStrong:
		return d.Levels[2], nil
	case ManualStrength:
		expression := d.Template
		for _, param := range d.Params {
			value, set := manual[param.Name]
			if !set {
				value = param.Default
			}
			expression = strings.ReplaceAll(expression, "{"+param.Name+"}", strconv.FormatFloat(min(param.Max, max(param.Min, value)), 'f', -1, 64))
		}
		return expression, nil
	}
	return "", fmt.Errorf("transcode: filter %s has no level %q", d.Kind, level)
}
