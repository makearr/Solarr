// Package releasefacts turns what a video release name claims into the facts a profile or a target judges, before
// anything is downloaded (ADR-39: a name's claims stand in for measured facts until the probe replaces them). TV and
// movies read a release the same way.
package releasefacts

import (
	"cmp"
	"math"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/acquiring/indexer"
	"github.com/makearr/Solarr/internal/acquiring/judge"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/parsetv"
	"github.com/makearr/Solarr/internal/identify/quality"
	"github.com/makearr/Solarr/internal/identify/score"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// FromRelease stands a release name's claims in for measured facts.
func FromRelease(claims parsetv.Claims, releaseGroup string, raw indexer.RawItem, impl string) score.Facts {
	facts := score.Facts{
		Release: score.ReleaseFacts{Title: raw.Title, ReleaseGroup: releaseGroup, Seeders: raw.Seeders, Leechers: raw.Peers, Protocol: judge.ProtocolFor(impl), DownloadVolumeFactor: raw.DownloadVolumeFactor, PeerBytesPerSec: raw.PeerBytesPerSec},
		File: score.FileFacts{
			Source: Source(claims), VideoCodec: claims.VideoCodec, HDR: claims.HDR, AudioCodec: claims.AudioCodec,
			AudioChannels: claims.AudioChannels, AudioLanguages: claims.Languages, ReleaseGroup: releaseGroup, ProperRepack: claims.Version > 1, Revision: claims.Version,
		},
	}
	if claims.Resolution > 0 {
		facts.File.Resolution = strconv.Itoa(claims.Resolution) + "p"
	}
	return facts
}

// FromName is what a file's own name says of the release it came in; false unless it still names both the source and
// the group, so a name Solarr or a person has stripped says nothing.
func FromName(relPath string) (library.NameRelease, bool) {
	name := path.Base(relPath)
	name = strings.TrimSuffix(name, path.Ext(name))
	claims := parsetv.ParseClaims(name)
	source, group := Source(claims), parsetv.ParseReleaseGroup(name)
	if source == "" || group == "" {
		return library.NameRelease{}, false
	}
	return library.NameRelease{Title: name, Source: source, Group: group, Revision: claims.Version}, true
}

// Source is the source a profile ranks: a remux is its own, a rip is the disc or the broadcast it came from.
func Source(claims parsetv.Claims) string {
	if claims.Remux {
		return "remux"
	}
	switch claims.Source {
	case "bdrip", "brrip":
		return "bluray"
	case "pdtv", "sdtv", "dsr", "tvrip":
		return "hdtv"
	}
	return claims.Source
}

// videoShare is the part of a file's bits the picture takes; the sound is the rest. A guess, as the size is the
// only fact before download, and good enough to rank a bloated release above a starved one.
const videoShare = 0.92

// EstimateBitrate stands the release's size over its length in for the bitrate the probe will measure; items is how
// many episodes (or movies) the size covers.
func EstimateBitrate(facts *score.Facts, sizeBytes int64, items int, runtimeMs int64) {
	if sizeBytes <= 0 || items <= 0 || runtimeMs <= 0 {
		return
	}
	overall := float64(sizeBytes) * 8 / (float64(items) * float64(runtimeMs) / 1000)
	if math.IsNaN(overall) || math.IsInf(overall, 0) || overall < 0 || overall >= float64(1<<63-1) {
		return
	}
	facts.File.OverallBitrate = int64(overall)
	video := overall * videoShare
	if math.IsNaN(video) || math.IsInf(video, 0) || video < 0 || video >= float64(1<<63-1) {
		facts.File.OverallBitrate = 0
		return
	}
	facts.File.VideoBitrate = int64(video)
}

// QualityTitle is Sonarr's and Radarr's "WEBDL-1080p": the source and the resolution a name claims.
func QualityTitle(claims parsetv.Claims) string {
	source := map[string]string{"webdl": "WEBDL", "webrip": "WEBRip", "bluray": "Bluray", "bdrip": "Bluray", "brrip": "Bluray", "hdtv": "HDTV", "dvd": "DVD", "sdtv": "SDTV", "pdtv": "SDTV", "dsr": "SDTV", "tvrip": "SDTV", "rawhd": "Raw-HD"}[claims.Source]
	if claims.Remux {
		source = "Bluray"
	}
	switch {
	case source == "":
		return ""
	case claims.Resolution == 0:
		return source
	case claims.Remux:
		return source + "-" + strconv.Itoa(claims.Resolution) + "p Remux"
	}
	return source + "-" + strconv.Itoa(claims.Resolution) + "p"
}

// VideoName is what a video file's name can say of its picture, sound and subtitles.
type VideoName struct {
	QualityTitle, VideoCodec, DynamicRange, AudioCodec, AudioChannels string
	// AudioLanguages and SubtitleLanguages are spelled as Radarr and Sonarr do: "[EN+DE]".
	AudioLanguages, SubtitleLanguages string
}

// VideoNameOf takes what the release name claims, and what the probe measured where the name says nothing; the languages
// are always the measured ones. An import and a later rename both name through it, so they agree.
func VideoNameOf(claims parsetv.Claims, measured library.NameFacts) VideoName {
	return VideoName{
		QualityTitle:   cmp.Or(QualityTitle(claims), measured.Resolution),
		VideoCodec:     strings.ToUpper(cmp.Or(claims.VideoCodec, measured.VideoCodec)),
		DynamicRange:   cmp.Or(claims.HDR, measured.HDR),
		AudioCodec:     strings.ToUpper(cmp.Or(claims.AudioCodec, measured.AudioCodec)),
		AudioChannels:  cmp.Or(claims.AudioChannels, measured.AudioChannels),
		AudioLanguages: languagesToken(measured.AudioLanguages, true), SubtitleLanguages: languagesToken(measured.SubtitleLanguages, false),
	}
}

// languagesToken lists each language once; English as the only audio language says nothing, as in Radarr and Sonarr.
func languagesToken(languages []string, skipEnglishOnly bool) string {
	var codes []string
	for _, language := range languages {
		if code := strings.ToUpper(language); code != "" && !slices.Contains(codes, code) {
			codes = append(codes, code)
		}
	}
	if len(codes) == 0 || (skipEnglishOnly && len(codes) == 1 && codes[0] == "EN") {
		return ""
	}
	return "[" + strings.Join(codes, "+") + "]"
}

// NameFactsOf is what the probe measured of a file not yet in the library, in the vocabulary the library stores.
func NameFactsOf(measured mediatool.Measured) library.NameFacts {
	facts := library.NameFacts{
		HDR: measured.HDR, AudioCodec: measured.AudioCodec, AudioChannels: measured.ChannelLayout,
		AudioLanguages: measured.AudioLanguages, SubtitleLanguages: measured.SubtitleLanguages,
	}
	if facts.AudioChannels == "" && measured.Channels > 0 {
		facts.AudioChannels = strconv.Itoa(measured.Channels)
	}
	if measured.VideoCodec != "" && measured.Height > 0 {
		facts.VideoCodec, facts.Resolution = mediatool.ReleaseVideoCodec(measured.VideoCodec), quality.ResolutionOf(measured.Width, measured.Height)
	}
	return facts
}

// FromFile is what the probe measured of a library file, as the facts a profile or a target judges.
func FromFile(file library.EpisodeFile) score.Facts {
	source := ""
	if file.RelPath != "" {
		source = Source(parsetv.ParseClaims(path.Base(file.RelPath)))
	}
	// What was recorded at grab outranks a guess from the library file's own name, which the naming scheme may have stripped.
	if file.ReleaseKnown() {
		source = file.ReleaseSource
	}
	// The release name and group are what a score by name reads, so an owned file is scored like the release it was.
	facts := score.Facts{Release: score.ReleaseFacts{Title: file.ReleaseTitle, ReleaseGroup: file.ReleaseGroup}, File: score.FileFacts{
		Source: source, ReleaseGroup: file.ReleaseGroup, ProperRepack: file.Revision > 1, Revision: int(file.Revision), ReleaseKnown: file.ReleaseKnown(),
		Resolution: file.Resolution, VideoCodec: file.VideoCodec, HDR: file.HDR, AudioCodec: file.AudioCodec,
		AudioChannels: file.AudioChannels, Container: file.Container, AudioLanguages: file.Languages, SubtitleLanguages: file.Subtitles,
		FrameRate: file.FrameRate, VideoBitrate: file.VideoBitrate, AudioBitrate: file.AudioBitrate, CRF: file.CRF,
		ColourDepth: int(file.ColourDepth), ChapterCount: int(max(file.Chapters, 0)), ChaptersProbed: file.Chapters >= 0,
	}}
	named := cmp.Or(file.ReleaseTitle, path.Base(file.RelPath))
	// A container often states no video bitrate; the whole file's is at least as high, so it never accuses wrongly.
	kbps := file.VideoBitrate / 1000
	if kbps == 0 && file.DurationMs > 0 {
		kbps = file.SizeBytes * 8 / file.DurationMs
	}
	facts.Release.Contradicted = Contradictions(named, file.Resolution, file.VideoCodec, kbps)
	distrust(&facts)
	return facts
}

// FromMeasured is what the probe measured of a file not yet in the library, as the facts a profile or a target judges;
// name is the file's own name, the only evidence of its source.
func FromMeasured(measured mediatool.Measured, name string) score.Facts {
	return score.Facts{File: score.FileFacts{
		Source: Source(parsetv.ParseClaims(path.Base(name))), Resolution: quality.ResolutionOf(measured.Width, measured.Height),
		VideoCodec: measured.VideoCodec, HDR: measured.HDR, AudioCodec: measured.AudioCodec, AudioChannels: measured.ChannelLayout,
		AudioLanguages: measured.AudioLanguages, SubtitleLanguages: measured.SubtitleLanguages, FrameRate: measured.FrameRate,
		VideoBitrate: measured.VideoBitrate, AudioBitrate: measured.AudioBitrate, CRF: measured.CRF, Container: measured.FormatName,
		Width: measured.Width, Height: measured.Height, DurationMs: measured.Duration.Milliseconds(), ScanType: measured.ScanType,
		ColourDepth: measured.VideoBitDepth, ChapterCount: measured.Chapters, ChaptersProbed: true,
	}}
}

// Arrived is FromMeasured with the release name the file came as (its download's, else its own), which a score by
// name reads.
func Arrived(measured mediatool.Measured, name, releaseTitle string) score.Facts {
	facts := FromMeasured(measured, name)
	if releaseTitle == "" {
		releaseTitle = strings.TrimSuffix(path.Base(name), path.Ext(name))
	}
	claims, group := parsetv.ParseClaims(releaseTitle), parsetv.ParseReleaseGroup(releaseTitle)
	// What the import records with the file, so the cutoff check afterwards compares the same.
	facts.File.Source, facts.File.ProperRepack = cmp.Or(Source(claims), facts.File.Source), claims.Version > 1
	facts.File.Revision = claims.Version
	facts.Release = score.ReleaseFacts{Title: releaseTitle, ReleaseGroup: group}
	facts.File.ReleaseGroup = group
	facts.Release.Contradicted = Contradictions(releaseTitle, facts.File.Resolution, facts.File.VideoCodec, cmp.Or(facts.File.VideoBitrate, measured.OverallBitrate)/1000)
	distrust(&facts)
	return facts
}

// CleanQuery drops the punctuation indexers' text search chokes on.
func CleanQuery(title string) string {
	var out strings.Builder
	for _, r := range strings.ReplaceAll(title, "&", " and ") {
		switch {
		case r == '\'' || r == '’':
		case r >= '0' && r <= '9', r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r > 127:
			out.WriteRune(r)
		default:
			out.WriteRune(' ')
		}
	}
	return strings.Join(strings.Fields(out.String()), " ")
}
