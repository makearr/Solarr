package score

import (
	"strings"

	"github.com/makearr/Solarr/internal/identify/model"
)

// Facts is what Evaluate reads about one candidate, split into ReleaseFacts (known
// before download) and FileFacts (known only after a probe, ADR-39).
type Facts struct {
	Release ReleaseFacts
	File    FileFacts
}

// The fields a name's claim can be contradicted in.
const (
	ClaimResolution = "resolution"
	ClaimCodec      = "video_codec"
	ClaimBitrate    = "video_bitrate"
)

// Contradiction is one thing a release name claims that the measured file does not bear out.
type Contradiction struct{ Field, Claimed, Measured string }

// Disproves says the claim is shown false; a small bitrate only makes it unlikely.
func (c Contradiction) Disproves() bool { return c.Field != ClaimBitrate }

// ReleaseFacts are claims about the candidate itself -- title, group, swarm health
// -- not about the media the release contains.
type ReleaseFacts struct {
	// Contradicted is where the measured file does not bear the name out; only a file that arrived has any.
	Contradicted []Contradiction
	Title        string
	ReleaseGroup string
	Seeders      int
	Leechers     int
	Protocol     string // "usenet" | "torrent" | "ddl"
	// DownloadVolumeFactor is how much of the download an indexer counts against the ratio: 0 freeleech, 0.5 half; nil when it does not say.
	DownloadVolumeFactor *float64
	// PeerBytesPerSec is how fast the one peer offering it sends; 0 when not known.
	PeerBytesPerSec int64
	// Blocked are the block list entries the name carries; only a release somebody offers has any.
	Blocked []model.Block
}

// FileFacts mirrors library.db's media_attributes table (measured half, ADR-39) --
// generic across media types, so a video and a music profile read different subsets.
type FileFacts struct {
	Resolution        string // "2160p" | "1080p" | "720p" | ...
	Source            string // "remux" | "bluray" | "webdl" | ...
	VideoCodec        string
	HDR               string
	AudioCodec        string
	AudioChannels     string // "7.1" | "5.1" | "2.0"
	BitDepth          int
	AudioLanguages    []string
	SubtitleLanguages []string
	// LyricsLanguages is the language a music file's lyrics are in, as the probe read it from the tags.
	LyricsLanguages []string
	EditionTokens   []string
	ReleaseGroup    string
	ProperRepack    bool
	// Revision counts the corrected releases: 2 for a PROPER, 3 for a v3; 0 where only ProperRepack is known.
	Revision int
	// AddedAt is when an owned file arrived, Unix seconds; 0 for a release and where it is not read.
	AddedAt int64
	// ReleaseKnown says Source, ReleaseGroup and ProperRepack are what was recorded when the file was grabbed, not a guess.
	ReleaseKnown   bool
	VideoBitrate   int64 // bits/sec
	AudioBitrate   int64
	OverallBitrate int64
	DurationMs     int64
	Width          int
	Height         int
	FrameRate      float64
	// CRF is the constant rate factor the encoder states; 0 when the file states none.
	CRF      float64
	ScanType string // "progressive" | "interlaced"
	// Container is ffprobe's own answer; Extension the file's name ending. Either alone stands for the container.
	Container  string
	Extension  string
	Lossless   bool
	SampleRate int
	// ColourDepth is the picture's bits per colour, 0 when unknown; ChapterCount the chapter marks, known only when ChaptersProbed.
	ColourDepth, ChapterCount int
	ChaptersProbed            bool
	// LossyOrigin holds the measured slices of a lossless file made from a lossy one; set by AsLossy, empty otherwise.
	LossyOrigin []model.BandLevel
}

// lossyOriginBitrate is what a lossless file made from a lossy one is judged as, in bits per second.
const lossyOriginBitrate = 128_000

// AsLossy is the file as what its samples say it is: an MP3 of at most 128 kbps, whatever holds it now. slices are the
// measurements that said so.
func (file FileFacts) AsLossy(slices []model.BandLevel) FileFacts {
	file.Lossless, file.AudioCodec, file.Extension, file.Container, file.BitDepth = false, "mp3", "mp3", "mp3", 0
	file.AudioBitrate, file.OverallBitrate = lossyOriginBitrate, lossyOriginBitrate
	file.LossyOrigin = slices
	return file
}

// stringField resolves a scoring spec's field name to a string. File-level facts
// win over release-level ones for fields both could carry (release_group, ADR-39).
func (facts Facts) stringField(field string) (string, bool) {
	switch field {
	case "title":
		return facts.Release.Title, facts.Release.Title != ""
	case "protocol":
		return facts.Release.Protocol, facts.Release.Protocol != ""
	case "release_group":
		if facts.File.ReleaseGroup != "" {
			return facts.File.ReleaseGroup, true
		}
		return facts.Release.ReleaseGroup, facts.Release.ReleaseGroup != ""
	case "resolution":
		return facts.File.Resolution, facts.File.Resolution != ""
	case "source":
		return facts.File.Source, facts.File.Source != ""
	case "video_codec":
		return facts.File.VideoCodec, facts.File.VideoCodec != ""
	case "hdr":
		return facts.File.HDR, facts.File.HDR != ""
	case "audio_codec":
		return facts.File.AudioCodec, facts.File.AudioCodec != ""
	case "audio_channels":
		return facts.File.AudioChannels, facts.File.AudioChannels != ""
	case "scan_type":
		return facts.File.ScanType, facts.File.ScanType != ""
	case "container":
		name := facts.File.Container
		if name == "" {
			name = facts.File.Extension
		}
		return CanonicalContainer(name), name != ""
	case "extension":
		extension := strings.ToLower(strings.TrimPrefix(facts.File.Extension, "."))
		return extension, extension != ""
	default:
		return "", false
	}
}

// listField resolves a scoring spec's field name to a list value, for the "has"
// operator.
func (facts Facts) listField(field string) ([]string, bool) {
	switch field {
	case "edition_tokens":
		if len(facts.File.EditionTokens) > 0 {
			return facts.File.EditionTokens, true
		}
		return nil, false
	case "audio_languages":
		return facts.File.AudioLanguages, len(facts.File.AudioLanguages) > 0
	case "subtitle_languages":
		return facts.File.SubtitleLanguages, len(facts.File.SubtitleLanguages) > 0
	case "lyrics_languages":
		return facts.File.LyricsLanguages, len(facts.File.LyricsLanguages) > 0
	default:
		return nil, false
	}
}

// numberField resolves a scoring spec's field name to a numeric value, for
// gte/gt/lte/lt.
func (facts Facts) numberField(field string) (float64, bool) {
	switch field {
	case "seeders":
		return float64(facts.Release.Seeders), true
	case "leechers":
		return float64(facts.Release.Leechers), true
	case "bit_depth":
		return float64(facts.File.BitDepth), facts.File.BitDepth != 0
	case "sample_rate":
		return float64(facts.File.SampleRate), facts.File.SampleRate != 0
	case "frame_rate":
		return facts.File.FrameRate, facts.File.FrameRate != 0
	case "video_bitrate":
		return float64(facts.File.VideoBitrate), facts.File.VideoBitrate != 0
	case "audio_bitrate":
		return float64(facts.File.AudioBitrate), facts.File.AudioBitrate != 0
	case "overall_bitrate":
		return float64(facts.File.OverallBitrate), facts.File.OverallBitrate != 0
	default:
		return 0, false
	}
}

func containsFold(list []string, target string) bool {
	for _, item := range list {
		if strings.EqualFold(item, target) {
			return true
		}
	}
	return false
}

// RevisionNumber is 1 for a first release, more for a corrected one.
func (file FileFacts) RevisionNumber() int {
	if file.ProperRepack {
		return max(file.Revision, 2)
	}
	return max(file.Revision, 1)
}
