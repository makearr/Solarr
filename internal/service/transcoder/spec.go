package transcoder

import (
	"math"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/transcode"
)

// BuildInput is everything BuildSpec turns into ffmpeg-side values.
type BuildInput struct {
	File   transcode.File
	Plan   Plan
	Target settings.QualityTarget
	Setup  settings.TranscodeSetup
	Pass   PassSettings
	// Marker is the SOLARR_TRANSCODED value this conversion writes.
	Marker  string
	Encoder transcode.EncoderSupport
	Device  string
	// FullGPU keeps frames on the GPU; the caller asks transcode.CanRunOnGPU first.
	FullGPU, Tolerant bool
	Input, Output     string
	// Loudness is loudnorm's first-pass measurement of each audio stream, by index, for the streams that were measured.
	Loudness map[int]transcode.Loudness
}

// maxQuality is the highest quality number an encoder of the codec takes.
func maxQuality(codec transcode.Codec) float64 {
	if codec == transcode.CodecAV1 || codec == transcode.CodecVP9 {
		return 63
	}
	return 51
}

// BuildSpec is the only place settings become ffmpeg-side values: encoder, quality in the encoder's scale, bitrate cap, filters, tags.
func BuildSpec(in BuildInput) transcode.ConvertSpec {
	plan, setup := in.Plan, in.Setup
	spec := transcode.ConvertSpec{
		Input: in.Input, Output: in.Output, Container: plan.Container, Engine: in.Encoder.Engine, Device: in.Device,
		FullGPU: in.FullGPU, Tolerant: in.Tolerant, Marker: in.Marker, Kind: transcode.Audio,
	}
	if len(plan.Video) > 0 {
		spec.Kind = transcode.Video
	}
	sources := map[int]transcode.Stream{}
	for _, stream := range in.File.Streams {
		sources[stream.Index] = stream
	}
	for _, stream := range plan.Video {
		spec.Video = append(spec.Video, videoOut(in, stream, sources[stream.Index]))
	}
	for _, stream := range plan.Audio {
		spec.Audio = append(spec.Audio, audioOut(setup.Audio, stream, sources[stream.Index], in.Pass.BitrateScale(), in.Loudness))
	}
	for _, stream := range plan.Subtitles {
		if stream.Action == ActionDrop {
			continue
		}
		spec.Subtitles = append(spec.Subtitles, transcode.SubtitleOut{
			Index: stream.Index, Copy: stream.Action == ActionCopy, Codec: stream.Codec,
			Language: stream.Language, Title: stream.Title, Default: stream.Default, Forced: stream.Forced,
		})
	}
	for _, stream := range plan.Other {
		switch {
		case stream.Action != ActionCopy:
		case stream.Type == transcode.StreamVideo:
			spec.Covers = append(spec.Covers, stream.Index)
		case stream.Type == transcode.StreamAttachment:
			spec.KeepFonts = append(spec.KeepFonts, stream.Index)
		}
	}
	spec.CustomTags = len(spec.Covers) == 0
	spec.Tags = keptTags(in.File.Tags, setup.Audio.Normalize != settings.StrengthOff && setup.Audio.Normalize != "" && plan.EncodesAudio)
	return spec
}

// keptTags are the file's tags a conversion writes back; the old marker is replaced, not copied.
func keptTags(tags map[string]string, normalising bool) map[string]string {
	kept := map[string]string{}
	for key, value := range tags {
		if strings.EqualFold(key, transcode.MarkerKey) || !transcode.KeepTag(key, normalising) {
			continue
		}
		kept[key] = value
	}
	return kept
}

func videoOut(in BuildInput, stream StreamPlan, source transcode.Stream) transcode.VideoOut {
	if stream.Action == ActionCopy {
		return transcode.VideoOut{Index: stream.Index, Copy: true}
	}
	setup := in.Setup
	out := transcode.VideoOut{
		Index: stream.Index, Encoder: in.Encoder.Encoder, Preset: preset(in),
		TenBit: stream.BitDepth > 8 && in.Encoder.TenBit, HDR: string(stream.HDR), Tune: in.Target.EncoderTune, Crop: stream.Crop,
		Filters: videoFilters(setup.Video, source.Interlaced),
	}
	out.Rate = rateControl(in, stream, source)
	width, height := source.Width, source.Height
	if stream.Crop != nil {
		width, height = stream.Crop.Width, stream.Crop.Height
	}
	if stream.Width != width || stream.Height != height {
		out.Width, out.Height = stream.Width, stream.Height
	}
	if seconds := setup.Encode.KeyframeSeconds; seconds > 0 && stream.FPS > 0 {
		out.KeyframeFrames = max(1, int(math.Round(stream.FPS*float64(seconds))))
	}
	if stream.FPS > 0 && math.Abs(stream.FPS-source.FrameRate) > 0.01 {
		out.FPS = stream.FPS
	}
	if stream.HDR == HDRKeep {
		out.ColorPrimaries, out.ColorSpace, out.ColorTransfer = "bt2020", "bt2020nc", "smpte2084"
		if source.HDR == "hlg" {
			out.ColorTransfer = "arib-std-b67"
		}
	}
	return out
}

// rateControl puts the setup's quality or bitrate in the encoder's own scale; a GPU engine adds its offset.
func rateControl(in BuildInput, stream StreamPlan, source transcode.Stream) transcode.RateControl {
	encode := in.Setup.Encode
	rate := transcode.RateControl{Lookahead: in.Encoder.Lookahead, QualityMode: in.Encoder.QualityMode}
	if encode.RateMode == settings.RateBitrate {
		rate.Mode = transcode.RateModeBitrate
		rate.BitrateKbps = stream.BitrateKbps
		if in.Pass.VideoBitrateKbps > 0 {
			rate.BitrateKbps = in.Pass.VideoBitrateKbps
		}
		if sourceKbps := source.BitrateBps / 1000; sourceKbps > 0 && sourceKbps < rate.BitrateKbps {
			rate.BitrateKbps = sourceKbps
		}
		rate.BitrateKbps = int64(float64(rate.BitrateKbps) * in.Pass.BitrateScale())
		return rate
	}
	rate.Mode = transcode.RateModeQuality
	rate.Quality = encode.Quality
	if in.Pass.Quality > 0 {
		rate.Quality = in.Pass.Quality
	}
	if in.Encoder.Engine != transcode.Software {
		rate.Quality += encode.HardwareQualityOffset
	}
	rate.Quality = math.Min(math.Max(rate.Quality, 1), maxQuality(in.Encoder.Codec))
	return rate
}

// preset is the pass's preset, else the setup's.
func preset(in BuildInput) string {
	if in.Pass.Preset != "" {
		return in.Pass.Preset
	}
	return string(in.Setup.Encode.Preset)
}

// deinterlaces says a video is deinterlaced: always on "on", never on "off", and on "auto" only when it is interlaced.
func deinterlaces(mode settings.DeinterlaceMode, interlaced bool) bool {
	switch mode {
	case settings.DeinterlaceOn:
		return true
	case settings.DeinterlaceOff:
		return false
	}
	return interlaced
}

func videoFilters(filters settings.VideoFilters, interlaced bool) []transcode.VideoFilter {
	var out []transcode.VideoFilter
	if deinterlaces(filters.Deinterlace, interlaced) {
		out = append(out, transcode.VideoFilter{Kind: transcode.FilterDeinterlace})
	}
	add := func(kind transcode.VideoFilterKind, strength settings.FilterStrength) {
		if strength != settings.StrengthOff && strength != "" {
			out = append(out, transcode.VideoFilter{Kind: kind, Strength: string(strength), Manual: filters.Manual[string(kind)]})
		}
	}
	add(transcode.FilterDeflicker, filters.Deflicker)
	denoise := transcode.FilterNLMeans
	switch filters.DenoiseMethod {
	case settings.DenoiseHQDN3D:
		denoise = transcode.FilterHQDN3D
	case settings.DenoiseBM3D:
		denoise = transcode.FilterBM3D
	}
	add(denoise, filters.Denoise)
	add(transcode.FilterDeblock, filters.Deblock)
	add(transcode.FilterDering, filters.Dering)
	add(transcode.FilterDeband, filters.Deband)
	add(transcode.FilterVibrance, filters.Vibrance)
	sharpen := transcode.FilterCAS
	if filters.SharpenMethod == settings.SharpenSmartBlur {
		sharpen = transcode.FilterSmartBlur
	}
	add(sharpen, filters.Sharpen)
	return out
}

func audioOut(filters settings.AudioFilters, stream StreamPlan, source transcode.Stream, scale float64, loudness map[int]transcode.Loudness) transcode.AudioOut {
	out := transcode.AudioOut{Index: stream.Index, Language: stream.Language, Title: stream.Title, Default: stream.Default}
	if stream.Action == ActionCopy {
		out.Copy = true
		return out
	}
	out.Encoder, out.BitrateKbps, out.Channels, out.SampleRate = transcode.AudioEncoder(stream.Codec), int64(float64(stream.BitrateKbps)*scale), stream.Channels, stream.SampleRate
	add := func(kind transcode.AudioFilterKind, strength settings.FilterStrength) {
		if strength != settings.StrengthOff && strength != "" {
			out.Filters = append(out.Filters, transcode.AudioFilter{Kind: kind, Strength: string(strength), Manual: filters.Manual[string(kind)]})
		}
	}
	add(transcode.AudioDeclip, filters.Declip)
	denoise := transcode.AudioDenoiseFFT
	if filters.DenoiseMethod == settings.AudioDenoiseNLM {
		denoise = transcode.AudioDenoiseNLM
	}
	add(denoise, filters.Denoise)
	if def, known := transcode.LookupFilter(string(transcode.AudioDialogEnhance)); known && slices.Contains(def.Channels, source.Channels) {
		add(transcode.AudioDialogEnhance, filters.DialogEnhance)
	}
	add(transcode.AudioBass, filters.Bass)
	add(transcode.AudioTreble, filters.Treble)
	add(transcode.AudioCompress, filters.Compress)
	normalize := transcode.AudioNormalize
	if filters.NormalizeMethod == settings.NormalizeDynaudnorm {
		normalize = transcode.AudioDynamicNorm
	}
	add(normalize, filters.Normalize)
	if measured, found := loudness[stream.Index]; found {
		for index := range out.Filters {
			if out.Filters[index].Kind == transcode.AudioNormalize {
				out.Filters[index].Measured = &measured
			}
		}
	}
	return out
}

// DropAbsentFilters leaves out the filters this ffmpeg is known not to have, so a setup that asks for one converts without
// it instead of failing; a filter nobody has checked for stays.
func DropAbsentFilters(spec transcode.ConvertSpec, has map[string]bool) transcode.ConvertSpec {
	absent := func(kind string) bool {
		def, known := transcode.LookupFilter(kind)
		return known && def.Needs != "" && !has[def.Needs] && hasKey(has, def.Needs)
	}
	video := make([]transcode.VideoOut, len(spec.Video))
	for index, stream := range spec.Video {
		stream.Filters = slices.DeleteFunc(slices.Clone(stream.Filters), func(f transcode.VideoFilter) bool { return absent(string(f.Kind)) })
		video[index] = stream
	}
	audio := make([]transcode.AudioOut, len(spec.Audio))
	for index, stream := range spec.Audio {
		stream.Filters = slices.DeleteFunc(slices.Clone(stream.Filters), func(f transcode.AudioFilter) bool { return absent(string(f.Kind)) })
		audio[index] = stream
	}
	spec.Video, spec.Audio = video, audio
	return spec
}

func hasKey(has map[string]bool, key string) bool { _, found := has[key]; return found }
