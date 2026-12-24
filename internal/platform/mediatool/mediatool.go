// Package mediatool runs the external media tools ADR-30 keeps out of the binary.
// The Go binary stays pure and static; the image carries ffprobe and fpcalc, and
// they are invoked here as batched subprocesses.
package mediatool

import (
	"context"
	"errors"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// ErrToolMissing reports a tool that is not on PATH. A missing tool degrades rather
// than failing the import (ADR-30), so callers test for this rather than giving up.
var ErrToolMissing = errors.New("mediatool: not on PATH")

// ErrNoEmbeddedPicture reports a file that carries no cover art of its own.
var ErrNoEmbeddedPicture = errors.New("mediatool: no embedded picture")

// Tags are the fields a file carries. **Keys are lowercased**: the same tag is
// ARTIST in Vorbis comments and artist in ID3, and a caller must not have to know
// which container it came from.
type Tags map[string]string

// First returns the first present name's value, ignoring punctuation: one logical tag (MusicBrainz's release group id via kid3) is spelled three ways by container (documentation/internals/media-tools.md), and an alias list is only as complete as the last tagger used.
func (t Tags) First(names ...string) string {
	for _, name := range names {
		wanted := squeeze(name)
		for key, value := range t {
			if value != "" && squeeze(key) == wanted {
				return value
			}
		}
	}
	return ""
}

// squeeze reduces a tag name to its letters and digits, lowercased, so the three
// spellings above collapse to one.
func squeeze(name string) string {
	var reduced strings.Builder
	reduced.Grow(len(name))
	for _, r := range name {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			reduced.WriteRune(unicode.ToLower(r))
		}
	}
	return reduced.String()
}

// Measured is what the file actually is, as opposed to what a release name claims.
// ADR-39: facts win. The fields line up with media_object's columns.
type Measured struct {
	FormatName     string
	Duration       time.Duration
	OverallBitrate int64
	AudioBitrate   int64
	VideoBitrate   int64
	AudioCodec     string
	VideoCodec     string
	SampleRate     int
	// BitDepth is 0 when ffprobe reports none -- meaningful for a lossless
	// codec (FLAC, ALAC, WAV); a lossy codec decodes to float internally and
	// has no real bit depth to report (ADR-39's measured-attributes list).
	BitDepth int
	Channels int
	// VideoBitDepth is the picture's colour depth (8, 10, 12), 0 for a file with no picture or no statement.
	VideoBitDepth int
	// Chapters is how many chapter marks the file carries; 0 is none.
	Chapters int
	Width    int
	Height   int
	// PixelAspect is the width of a pixel over its height; 0 when the file states none, which means square.
	PixelAspect float64
	// AudioLanguages and LyricsLanguages are two-letter codes; empty when the file states none.
	AudioLanguages  []string
	LyricsLanguages []string
	// The facts of a video file's picture and tracks; zero for audio. HDR is "" for sdr, else dolby-vision,
	// hdr10plus, hdr10 or hlg; ChannelLayout is "5.1", "2.0" and so on; SubtitleLanguages are the embedded tracks'.
	FrameRate         float64
	ScanType          string
	HDR               string
	ChannelLayout     string
	SubtitleLanguages []string
	// SubtitleTracks are the embedded subtitle streams one by one, in stream order.
	SubtitleTracks []SubtitleTrack
	// CRF is the constant rate factor the encoder's own settings state, read from the file's start; 0 when it states none.
	CRF float64
}

// ReleaseVideoCodec is ffprobe's codec_name in the vocabulary a release name uses.
func ReleaseVideoCodec(codec string) string {
	switch strings.ToLower(codec) {
	case "hevc":
		return "h265"
	case "mpeg2video":
		return "mpeg2"
	case "mpeg4":
		return "xvid"
	}
	return strings.ToLower(codec)
}

// SubtitleTrack is one embedded subtitle stream; Language is a two-letter code, empty when the stream states none.
type SubtitleTrack struct {
	Language        string
	Codec           string
	Forced          bool
	HearingImpaired bool
}

// Probe is one file, as one invocation reported it.
type Probe struct {
	// Path is the path that was asked for, not the one the tool echoed back --
	// results are matched to requests positionally.
	Path     string
	Tags     Tags
	Measured Measured

	// Err is why this one file failed, when the rest of the batch succeeded. A
	// batch does not fail because one file in it is unreadable.
	Err error
	// Raw is what ffprobe printed when the file failed, cut to RawLimit bytes; empty for a file that probed.
	Raw string
}

// RawLimit is how much of a failed probe's output is kept.
const RawLimit = 4096

// Fingerprint is one file's acoustic fingerprint (ADR-35). Chromaprint identifies
// the same audio across formats, which no hash can do.
type Fingerprint struct {
	Path        string
	Duration    time.Duration
	Chromaprint string
	// Partial marks a fingerprint fpcalc produced while still failing: usable and worth knowing about, since a damaged file is what fingerprinting is for.
	Partial bool
	Err     error
}

// ListSeparator joins the values of a tag that holds several.
const ListSeparator = "\x1f"

// TagEdit is one file's tag changes: Fill only where the file has no value, Set wherever the
// file's value differs, Cover (a JPEG path) embedded only when the file carries no picture.
type TagEdit struct {
	Path  string
	Fill  Tags
	Set   Tags
	Cover string
	// Wrote is what was written to the file before: a field holding something else since is left alone.
	Wrote Tags
	// Change writes a field only while the file still says Expect.
	Change map[string]TagChange
	// Uncover removes the picture with this SHA-256.
	Uncover string
	// Replace writes a field where the file says something else; an empty value leaves the field alone.
	Replace Tags
	// Dry answers what the edit would change without saving the file.
	Dry bool
}

// TagChange is one field's guarded write; an empty value is an absent field, so an empty To removes it.
type TagChange struct {
	Expect string `json:"expect"`
	To     string `json:"to"`
}

// TagResult is one edit's outcome: the keys the file actually changed ("cover" for the
// picture), or why it could not be written.
type TagResult struct {
	Changed []string
	// Before and After give each changed text field's value, read back from the file.
	Before, After Tags
	// Held are the fields left alone because the file says something else than was expected.
	Held []string
	// CoverSHA names the picture that was embedded.
	CoverSHA string
	Err      error
}

// Tool is ADR-30's interface. Every method takes a slice: a subprocess per file on
// the caller's hot path is what ADR-28 rules out, so the batch is one call.
type Tool interface {
	// Available reports which tools are missing rather than failing obscurely at
	// import time. It is what readiness checks.
	Available(ctx context.Context) error
	ReadTags(ctx context.Context, paths []string) ([]Probe, error)
	// WriteTags answers one result per edit, in order; the error is the batch failing as a
	// whole (the tool missing, the context cancelled).
	WriteTags(ctx context.Context, edits []TagEdit) ([]TagResult, error)
	Fingerprint(ctx context.Context, paths []string) ([]Fingerprint, error)
	// AudioStreamMD5 hashes a file's audio packets, so a tag write can be shown to have left them alone.
	AudioStreamMD5(ctx context.Context, path string) (string, error)
}

// parseInt reads a numeric field ffprobe reports as a string, treating anything
// unparseable as absent -- "N/A" is a routine value for a stream that has none.
func parseInt(value string) int64 {
	parsed, err := strconv.Atoi(value)
	if err != nil {
		return 0
	}
	return int64(parsed)
}

// parseSeconds reads ffprobe's fractional-second duration.
func parseSeconds(value string) time.Duration {
	seconds, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return 0
	}
	return durationFromSeconds(seconds)
}

func durationFromSeconds(seconds float64) time.Duration {
	nanoseconds := seconds * float64(time.Second)
	if math.IsNaN(nanoseconds) || math.IsInf(nanoseconds, 0) || nanoseconds < 0 || nanoseconds >= float64(1<<63-1) {
		return 0
	}
	return time.Duration(nanoseconds)
}

// losslessCodecs are ffprobe's codec_name values for lossless audio; a "pcm_*" prefix covers every WAV/AIFF sample format, so it is a prefix check.
var losslessCodecs = map[string]bool{
	"flac": true, "alac": true, "ape": true, "wavpack": true, "tta": true,
}

// LosslessCodec says an ffprobe audio codec_name is lossless.
func LosslessCodec(codec string) bool {
	codec = strings.ToLower(codec)
	return losslessCodecs[codec] || strings.HasPrefix(codec, "pcm_")
}
