package inspect

import (
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/importing/rules"
	"github.com/makearr/Solarr/internal/platform/filekind"
)

// Class is what role one file plays in an import (ADR-48's classify stage).
type Class string

// Every class Classify can produce.
const (
	ClassMedia    Class = "media"
	ClassArchive  Class = "archive"
	ClassArtwork  Class = "artwork"
	ClassSidecar  Class = "sidecar"
	ClassSubtitle Class = "subtitle"
	ClassJunk     Class = "junk"
	// ClassDocument is a plain-text, web or Word file: never media, and a book library does not take it as a book.
	ClassDocument Class = "document"
	ClassUnknown  Class = "unknown"
)

// DefaultMediaSizeFloorBytes is the minimum size for a media-extension file to count as media, not junk: 64 KiB keeps a short real track and catches a "sample.mp3" or truncated download.
const DefaultMediaSizeFloorBytes = 64 * 1024

var archiveExtensions = map[string]bool{
	".zip": true, ".rar": true, ".7z": true, ".tar": true, ".gz": true, ".bz2": true,
	".xz": true, ".cbz": true, ".cbr": true,
}

var documentExtensions = map[string]bool{
	".txt": true, ".html": true, ".htm": true, ".rtf": true, ".doc": true, ".docx": true, ".odt": true,
}

var sidecarExtensions = map[string]bool{
	".cue": true, ".nfo": true, ".m3u": true, ".m3u8": true, ".log": true,
}

// junkNames matches case-insensitively against the whole filename (not just the
// extension) -- these are debris every OS or download tool leaves behind, never
// content.
var junkNames = map[string]bool{
	"thumbs.db": true, "desktop.ini": true, ".ds_store": true, ".ds store": true,
}

// multipartVolumeRe recognises a multipart archive volume that its own
// extension alone would misfile, e.g. "Album.r00" or "Album.7z.001".
var multipartVolumeRe = regexp.MustCompile(`(?i)\.(r\d{2}|7z\.\d{3})$`)

// isArchivePart recognises a multipart archive volume, e.g. "Album.r00" or
// "Album.part02.rar".
func isArchivePart(name string) bool {
	lower := strings.ToLower(name)
	if multipartVolumeRe.MatchString(lower) {
		return true
	}
	return strings.Contains(lower, ".part") && strings.HasSuffix(lower, ".rar")
}

// ClassOfName is what a file's name alone says it is, whatever its size.
func ClassOfName(name string) Class { return classify(name, 0, 0, true) }

// classify assigns one class to a file by name and size; below floor a media extension is Junk (ADR-48's "sample.mp3"). Ebooks count as media only for a book library's import.
func classify(relPath string, sizeBytes, floor int64, books bool) Class {
	name := path.Base(relPath)
	// macOS resource forks, and the files Sonarr and Radarr refuse outright (scripts, shortcuts, programs), are debris.
	if junkNames[strings.ToLower(name)] || rules.HiddenFile(name) != nil || rules.Extension(name, nil) != nil {
		return ClassJunk
	}
	if isArchivePart(name) {
		return ClassArchive
	}
	ext := strings.ToLower(path.Ext(name))
	kind := filekind.Of(name)
	switch {
	case kind == filekind.Audio || kind == filekind.Video || (books && kind == filekind.Book):
		if sizeBytes < floor || inSampleFolder(relPath) || (kind == filekind.Video && isReleaseAdvert(name)) {
			return ClassJunk
		}
		return ClassMedia
	case archiveExtensions[ext]:
		return ClassArchive
	case kind == filekind.Image:
		return ClassArtwork
	case sidecarExtensions[ext]:
		return ClassSidecar
	case kind == filekind.Subtitle:
		return ClassSubtitle
	case documentExtensions[ext]:
		return ClassDocument
	case ext == "":
		return ClassUnknown
	default:
		return ClassUnknown
	}
}

// inSampleFolder reports a path with a segment that is exactly "sample", as Sonarr refuses it: a release's preview clip
// is above the size floor and needs no ffprobe to be recognised.
func inSampleFolder(relPath string) bool {
	segments := strings.Split(path.Dir(relPath), "/")
	return slices.ContainsFunc(segments, func(segment string) bool { return strings.EqualFold(segment, "sample") })
}

// releaseGroupAdverts are the groups whose releases carry a promo clip named after the group.
var releaseGroupAdverts = map[string]bool{"etrg": true, "rarbg": true, "yts": true, "yify": true, "ettv": true, "eztv": true}

// siteStem is a file name that is only a web address, as a tracker's promo clip is named.
var siteStem = regexp.MustCompile(`(?i)^(?:www\.)?[a-z0-9-]+\.(?:com|net|org|cc|me|to|am|ag|io|tv|xyz)$`)

// isReleaseAdvert says a video's name is a release's own sample or a tracker's promo clip, which no probe is needed to tell from the feature.
func isReleaseAdvert(name string) bool {
	stem := strings.ToLower(strings.TrimSuffix(name, path.Ext(name)))
	if stem == "sample" || releaseGroupAdverts[stem] || siteStem.MatchString(stem) {
		return true
	}
	return strings.HasSuffix(stem, "-sample") || strings.HasSuffix(stem, ".sample") || strings.HasSuffix(stem, "_sample")
}

// File is one file Run found, classified.
type File struct {
	RelPath   string
	SizeBytes int64
	ModTime   time.Time
	Class     Class
	// Small marks a video below VideoSizeFloorBytes, which the import screen takes only against a known running time.
	Small bool
}

// VideoSizeFloorBytes is smaller than most real episodes and films.
const VideoSizeFloorBytes = 30 << 20

func smallVideo(relPath string, sizeBytes int64) bool {
	return sizeBytes < VideoSizeFloorBytes && filekind.Of(relPath) == filekind.Video
}

// Narrow is unit as a walk with floor and books would have classified its media; a file no longer media moves to Other.
func Narrow(unit Unit, floor int64, books bool) Unit {
	if floor <= 0 {
		floor = DefaultMediaSizeFloorBytes
	}
	narrowed := unit
	narrowed.Media, narrowed.Other = nil, append([]File(nil), unit.Other...)
	for _, file := range unit.Media {
		file.Class = classify(file.RelPath, file.SizeBytes, floor, books)
		if file.Class == ClassMedia {
			narrowed.Media = append(narrowed.Media, file)
		} else {
			narrowed.Other = append(narrowed.Other, file)
		}
	}
	return narrowed
}

// LargestVideo is a unit's biggest media file when it is a video: the feature of a film's or an episode's folder.
func LargestVideo(unit Unit) (File, bool) {
	var largest File
	found := false
	for _, file := range unit.Media {
		if !found || file.SizeBytes > largest.SizeBytes {
			largest, found = file, true
		}
	}
	return largest, found && filekind.Of(largest.RelPath) == filekind.Video
}
