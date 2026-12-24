package mediatool

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// Tool names, in one place: they are what the image installs and what readiness
// reports as missing (documentation/internals/media-tools.md).
const (
	ffprobeBinary = "ffprobe"
	fpcalcBinary  = "fpcalc"
	// fpcalcSeconds matches what AcoustID itself fingerprints (its own docs and
	// DroppedNeedle's recipe both use two minutes).
	fpcalcSeconds = "120"
	ffmpegBinary  = "ffmpeg"
	// tagBinary is the mutagen helper the image carries (revision D3, solarr-tag beside this file).
	tagBinary = "solarr-tag"
)

// BackgroundIONice is the disk priority of the probes, fingerprints and extractions that run in the background: last in best effort, so playback and imports go first without this ever starving.
var BackgroundIONice = IONice{Class: 2, Level: 7}

// maxEmbeddedPictureBytes bounds one extracted picture, the same ceiling the
// artwork jobs put on a downloaded image.
const maxEmbeddedPictureBytes = 20 << 20

// defaultParallelism is how many tool processes one Subprocess runs at once, across every
// concurrent call: a NAS served 7-12 cold probes a second at 8-32 and thrashed beyond (2026-09-27).
const defaultParallelism = 16

// perFileTimeout bounds one invocation. A file on a stalled network mount must not
// hold the batch open indefinitely -- section 15.2's shutdown deadline is 30s.
const perFileTimeout = 20 * time.Second

// retryTimeout is what a probe that failed once is given.
const retryTimeout = 3 * perFileTimeout

// Subprocess is the ADR-30 Tool backed by the tools the image carries.
type Subprocess struct {
	runner Runner
	// slots bound the processes running at once, shared by concurrent calls: storage pays per file.
	slots chan struct{}
	// decodeArgs gives the GPU decode input options for a frame read, nil for the processor; set once before use.
	decodeArgs func() []string
}

// WithHardwareDecode lets frame reads decode on a GPU, falling back to the processor when that fails.
func (s *Subprocess) WithHardwareDecode(args func() []string) *Subprocess {
	s.decodeArgs = args
	return s
}

// New builds it. A nil runner takes the real one; parallelism at or below zero takes
// the measured default.
func New(runner Runner, parallelism int) *Subprocess {
	if runner == nil {
		runner = ExecRunner{IONice: BackgroundIONice}
	}
	if parallelism <= 0 {
		parallelism = defaultParallelism
	}
	return &Subprocess{runner: runner, slots: make(chan struct{}, parallelism)}
}

// Available reports every missing tool at once rather than the first, so an operator
// installs them in one pass (the same rule as ADR-44's config validation).
func (s *Subprocess) Available(_ context.Context) error {
	var missing []error
	for _, binary := range ToolNames() {
		if err := s.runner.Lookup(binary); err != nil {
			missing = append(missing, err)
		}
	}
	return errors.Join(missing...)
}

// ReadTags probes every path and returns one result per path, in the order asked.
// A file that fails carries its own Err: one unreadable file does not fail a batch,
// because at 500k files there is always one.
func (s *Subprocess) ReadTags(ctx context.Context, paths []string) ([]Probe, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	if err := s.runner.Lookup(ffprobeBinary); err != nil {
		return nil, err
	}

	results := make([]Probe, len(paths))
	s.eachInParallel(ctx, len(paths), func(index int) {
		results[index] = s.probeOne(ctx, paths[index], perFileTimeout)
	})
	// A healthy file on a busy share can miss its deadline, and a scan registers no file it could not read: each failure
	// is asked once more, with longer to answer. A broken file fails again at once.
	var failed []int
	for index := range results {
		if results[index].Err != nil {
			failed = append(failed, index)
		}
	}
	s.eachInParallel(ctx, len(failed), func(at int) {
		results[failed[at]] = s.probeOne(ctx, paths[failed[at]], retryTimeout)
	})
	return results, ctx.Err()
}

// Fingerprint runs fpcalc over every path, one result per path, in order.
func (s *Subprocess) Fingerprint(ctx context.Context, paths []string) ([]Fingerprint, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	if err := s.runner.Lookup(fpcalcBinary); err != nil {
		return nil, err
	}

	results := make([]Fingerprint, len(paths))
	s.eachInParallel(ctx, len(paths), func(index int) {
		results[index] = s.fingerprintOne(ctx, paths[index])
	})
	return results, ctx.Err()
}

// maxTagBatch bounds one helper run: its edits travel as one argument, and one stalled file
// holds the whole run.
const maxTagBatch = 200

type tagResult struct {
	Path     string   `json:"path"`
	Changed  []string `json:"changed"`
	Held     []string `json:"held"`
	Before   Tags     `json:"before"`
	After    Tags     `json:"after"`
	CoverSHA string   `json:"cover_sha"`
	Error    string   `json:"error,omitempty"`
}

// WriteTags sets tags through the helper, maxTagBatch files per run.
func (s *Subprocess) WriteTags(ctx context.Context, edits []TagEdit) ([]TagResult, error) {
	if len(edits) == 0 {
		return nil, nil
	}
	if err := s.runner.Lookup(tagBinary); err != nil {
		return nil, err
	}
	outcomes := make([]TagResult, 0, len(edits))
	for start := 0; start < len(edits); start += maxTagBatch {
		batch := edits[start:min(start+maxTagBatch, len(edits))]
		results, err := s.writeBatch(ctx, batch)
		if err != nil {
			return nil, err
		}
		outcomes = append(outcomes, results...)
	}
	return outcomes, nil
}

func (s *Subprocess) writeBatch(ctx context.Context, edits []TagEdit) ([]TagResult, error) {
	type edit struct {
		Path    string               `json:"path"`
		Fill    Tags                 `json:"fill,omitempty"`
		Set     Tags                 `json:"set,omitempty"`
		Cover   string               `json:"cover,omitempty"`
		Wrote   Tags                 `json:"wrote,omitempty"`
		Change  map[string]TagChange `json:"change,omitempty"`
		Uncover string               `json:"uncover,omitempty"`
		Replace Tags                 `json:"replace,omitempty"`
		Dry     bool                 `json:"dry,omitempty"`
	}
	payload := make([]edit, len(edits))
	for i, one := range edits {
		payload[i] = edit(one)
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(len(edits))*perFileTimeout)
	defer cancel()
	select {
	case s.slots <- struct{}{}:
	case <-runCtx.Done():
		return nil, runCtx.Err()
	}
	output, err := s.runner.RunInput(runCtx, encoded, tagBinary)
	<-s.slots
	if err != nil {
		return nil, err
	}
	var results []tagResult
	if err := json.Unmarshal(output, &results); err != nil || len(results) != len(edits) {
		return nil, fmt.Errorf("mediatool: %s answered %d results for %d files: %w", tagBinary, len(results), len(edits), err)
	}
	outcomes := make([]TagResult, len(edits))
	for i, result := range results {
		outcomes[i].Changed, outcomes[i].Held, outcomes[i].CoverSHA = result.Changed, result.Held, result.CoverSHA
		outcomes[i].Before, outcomes[i].After = result.Before, result.After
		if result.Error != "" {
			outcomes[i].Err = fmt.Errorf("mediatool: write tags to %s: %s", result.Path, result.Error)
		}
	}
	return outcomes, nil
}

// eachInParallel runs work over count indices, at most the Subprocess's slots at a time across
// every call. Each call writes its own index, so the results need no lock.
func (s *Subprocess) eachInParallel(ctx context.Context, count int, work func(index int)) {
	var running sync.WaitGroup
	defer running.Wait()
	for index := range count {
		select {
		case s.slots <- struct{}{}:
		case <-ctx.Done():
			return
		}
		running.Go(func() {
			defer func() { <-s.slots }()
			work(index)
		})
	}
}

func (s *Subprocess) probeOne(ctx context.Context, path string, patience time.Duration) Probe {
	bounded, cancel := context.WithTimeout(ctx, patience)
	defer cancel()

	// A downloaded file is untrusted: a playlist-shaped one must not make the probe fetch a URL or open another file.
	output, err := s.runner.Run(bounded, ffprobeBinary,
		"-v", "error", "-protocol_whitelist", "file", "-print_format", "json", "-show_format", "-show_streams", "-show_chapters", path)
	if err != nil {
		return Probe{Path: path, Err: err, Raw: rawOutput(output)}
	}

	probe, err := parseProbe(output)
	if err != nil {
		return Probe{Path: path, Err: fmt.Errorf("mediatool: probe %s: %w", path, err), Raw: rawOutput(output)}
	}
	// The path asked for, never the filename ffprobe echoed: a tool's idea of the
	// name it was given is not something a result should be matched on.
	probe.Path = path
	return probe
}

func (s *Subprocess) fingerprintOne(ctx context.Context, path string) Fingerprint {
	bounded, cancel := context.WithTimeout(ctx, perFileTimeout)
	defer cancel()

	// -length bounds the decode: AcoustID matches on the first two minutes, so decoding a whole file costs time for nothing; not -raw, since AcoustID wants the compressed form.
	output, runErr := s.runner.Run(bounded, fpcalcBinary, "-length", fpcalcSeconds, "-json", path)

	var decoded struct {
		Duration    float64 `json:"duration"`
		Fingerprint string  `json:"fingerprint"`
	}
	decodeErr := json.Unmarshal(output, &decoded)

	// fpcalc exits non-zero on a partly decoded file yet prints a usable fingerprint; keeping a parsed one and reporting Partial retains the damaged files fingerprinting exists to identify.
	if decodeErr == nil && decoded.Fingerprint != "" {
		return Fingerprint{
			Path:        path,
			Duration:    durationFromSeconds(decoded.Duration),
			Chromaprint: decoded.Fingerprint,
			Partial:     runErr != nil,
		}
	}
	if runErr != nil {
		return Fingerprint{Path: path, Err: runErr}
	}
	if decodeErr != nil {
		return Fingerprint{Path: path, Err: fmt.Errorf("mediatool: fingerprint %s: %w", path, decodeErr)}
	}
	return Fingerprint{Path: path, Err: fmt.Errorf("mediatool: fingerprint %s: fpcalc returned none", path)}
}

// ffprobeOutput is only the fields that are used. ffprobe reports far more, and
// decoding the rest would make its every release a schema change here.
type ffprobeOutput struct {
	Format struct {
		FormatName string            `json:"format_name"`
		Duration   string            `json:"duration"`
		BitRate    string            `json:"bit_rate"`
		Tags       map[string]string `json:"tags"`
	} `json:"format"`
	Streams []struct {
		CodecName        string            `json:"codec_name"`
		CodecType        string            `json:"codec_type"`
		BitRate          string            `json:"bit_rate"`
		Duration         string            `json:"duration"`
		SampleRate       string            `json:"sample_rate"`
		BitsPerRawSample string            `json:"bits_per_raw_sample"`
		PixFmt           string            `json:"pix_fmt"`
		Channels         int               `json:"channels"`
		Width            int               `json:"width"`
		Height           int               `json:"height"`
		SampleAspect     string            `json:"sample_aspect_ratio"`
		Tags             map[string]string `json:"tags"`
		AvgFrameRate     string            `json:"avg_frame_rate"`
		RFrameRate       string            `json:"r_frame_rate"`
		FieldOrder       string            `json:"field_order"`
		ColorTransfer    string            `json:"color_transfer"`
		ChannelLayout    string            `json:"channel_layout"`
		Disposition      struct {
			AttachedPic     int `json:"attached_pic"`
			Forced          int `json:"forced"`
			HearingImpaired int `json:"hearing_impaired"`
		} `json:"disposition"`
		SideDataList []struct {
			SideDataType string `json:"side_data_type"`
		} `json:"side_data_list"`
	} `json:"streams"`
	Chapters []json.RawMessage `json:"chapters"`
}

func parseProbe(output []byte) (Probe, error) {
	var decoded ffprobeOutput
	if err := json.Unmarshal(output, &decoded); err != nil {
		return Probe{}, err
	}

	measured := Measured{
		FormatName:     decoded.Format.FormatName,
		Duration:       parseSeconds(decoded.Format.Duration),
		OverallBitrate: parseInt(decoded.Format.BitRate),
	}
	// Stream tags first, so a format-level tag of the same name wins: Vorbis
	// comments land at format level and are the authoritative copy.
	tags := Tags{}
	var streamLanguages, subtitleLanguages []string
	for _, stream := range decoded.Streams {
		mergeTags(tags, stream.Tags)
		switch stream.CodecType {
		case "audio":
			streamLanguages = append(streamLanguages, stream.Tags["language"])
			if measured.AudioCodec == "" {
				measured.AudioCodec = stream.CodecName
				measured.AudioBitrate = parseInt(stream.BitRate)
				// Matroska states no stream bit_rate; its muxer tag BPS carries it.
				if measured.AudioBitrate == 0 {
					measured.AudioBitrate = parseInt(firstTag(stream.Tags, "BPS", "BPS-eng"))
				}
				measured.SampleRate = int(parseInt(stream.SampleRate))
				measured.BitDepth = int(parseInt(stream.BitsPerRawSample))
				measured.Channels = stream.Channels
				measured.ChannelLayout = channelLayout(stream.ChannelLayout, stream.Channels)
			}
		case "subtitle":
			language := normaliseLanguage(stream.Tags["language"])
			if language != "" {
				subtitleLanguages = append(subtitleLanguages, language)
			}
			measured.SubtitleTracks = append(measured.SubtitleTracks, SubtitleTrack{
				Language: language, Codec: stream.CodecName, Forced: stream.Disposition.Forced != 0, HearingImpaired: stream.Disposition.HearingImpaired != 0,
			})
		case "video":
			// A cover picture is a video stream to ffprobe; it is not the file's picture.
			if measured.VideoCodec == "" && stream.Disposition.AttachedPic == 0 {
				measured.VideoCodec = stream.CodecName
				measured.VideoBitrate = parseInt(stream.BitRate)
				measured.Width = stream.Width
				measured.Height = stream.Height
				measured.VideoBitDepth = videoBitDepth(stream.BitsPerRawSample, stream.PixFmt)
				measured.PixelAspect = pixelAspect(stream.SampleAspect)
				measured.FrameRate = frameRate(stream.AvgFrameRate, stream.RFrameRate)
				measured.ScanType = scanType(stream.FieldOrder)
				measured.HDR = HDRFormat(stream.ColorTransfer, func(kind string) bool {
					for _, side := range stream.SideDataList {
						if strings.Contains(strings.ToLower(side.SideDataType), kind) {
							return true
						}
					}
					return false
				})
			}
		}
		// A container with no format-level duration still has one per stream.
		if measured.Duration == 0 {
			measured.Duration = parseSeconds(stream.Duration)
		}
	}
	measured.Chapters = len(decoded.Chapters)
	mergeTags(tags, decoded.Format.Tags)
	measured.SubtitleLanguages = uniqueStrings(subtitleLanguages)
	measured.AudioLanguages = audioLanguages(streamLanguages, tags)
	measured.LyricsLanguages = lyricsLanguages(tags)

	return Probe{Tags: tags, Measured: measured}, nil
}

// mergeTags lowercases every key, because the same tag is ARTIST in Vorbis comments
// and artist in ID3 and a caller must not have to know which it is reading.
func mergeTags(into Tags, from map[string]string) {
	for key, value := range from {
		into[strings.ToLower(key)] = value
	}
}

// ToolNames is what the image must carry and what readiness names when it does not.
func ToolNames() []string { return []string{ffprobeBinary, fpcalcBinary, ffmpegBinary, tagBinary} }

// EmbeddedPicture copies the first picture stream a file carries (its cover art)
// out unchanged, as the JPEG or PNG it was stored as. ErrNoEmbeddedPicture means
// the file has none, which is ordinary rather than a failure.
func (s *Subprocess) EmbeddedPicture(ctx context.Context, path string) ([]byte, error) {
	bounded, cancel := context.WithTimeout(ctx, perFileTimeout)
	defer cancel()

	output, err := s.runner.Run(bounded, ffmpegBinary,
		"-v", "error", "-protocol_whitelist", "file", "-i", path, "-an", "-map", "0:v:0?", "-c:v", "copy", "-frames:v", "1",
		"-f", "image2pipe", "pipe:1")
	if err != nil {
		// The optional map leaves no output stream at all for a file with no picture.
		if strings.Contains(err.Error(), "does not contain any stream") {
			return nil, ErrNoEmbeddedPicture
		}
		return nil, fmt.Errorf("mediatool: picture %s: %w", path, err)
	}
	if len(output) == 0 {
		return nil, ErrNoEmbeddedPicture
	}
	if len(output) > maxEmbeddedPictureBytes {
		return nil, fmt.Errorf("mediatool: picture %s: %d bytes exceeds %d", path, len(output), maxEmbeddedPictureBytes)
	}
	return output, nil
}

// pixelAspect reads ffprobe's "16:11"; 0 for "0:1", "N/A" or anything else that is no ratio.
func pixelAspect(ratio string) float64 {
	numerator, denominator, found := strings.Cut(ratio, ":")
	if !found {
		return 0
	}
	top, bottom := parseInt(numerator), parseInt(denominator)
	if top <= 0 || bottom <= 0 {
		return 0
	}
	return float64(top) / float64(bottom)
}

func firstTag(tags map[string]string, names ...string) string {
	for _, name := range names {
		if value := tags[name]; value != "" {
			return value
		}
	}
	return ""
}

// rawOutput is the part of a failed probe's output that is kept.
func rawOutput(output []byte) string {
	return string(output[:min(len(output), RawLimit)])
}

// videoBitDepth is the picture's colour depth: the stream's own statement, else what its pixel format implies; 0 when neither says.
func videoBitDepth(stated, pixelFormat string) int {
	if depth := int(parseInt(stated)); depth > 0 {
		return depth
	}
	switch {
	case strings.Contains(pixelFormat, "12le"), strings.Contains(pixelFormat, "12be"):
		return 12
	case strings.Contains(pixelFormat, "10le"), strings.Contains(pixelFormat, "10be"), strings.HasPrefix(pixelFormat, "p010"):
		return 10
	case pixelFormat != "":
		return 8
	}
	return 0
}
