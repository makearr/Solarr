package music

import (
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/importing/inspect"
)

var (
	// albumDiscSuffix is a disc marked on the end of an album name: "Title (Disc 2)", "Title [CD 1 of 3]".
	albumDiscSuffix = regexp.MustCompile(`(?i)\s*[(\[]\s*(?:disc|disk|cd)\s*0*(\d{1,2})(?:\s*of\s*\d{1,2})?\s*[)\]]\s*$`)
	// nameDiscTrackSegment is a "1-01" or "2.05" segment of a file name split on " - ".
	nameDiscTrackSegment = regexp.MustCompile(`^(\d{1,2})[-.](\d{2,3})$`)
	// nameDiscSegment is a "CD1" or "Disc 2" segment of a file name split on " - ".
	nameDiscSegment = regexp.MustCompile(`(?i)^(?:cd|disc|disk)\s*0*(\d{1,2})$`)
)

// StripDiscSuffix is an album title without a trailing "(Disc N)" marker, and the disc it named (0 when none).
func StripDiscSuffix(title string) (string, int) {
	found := albumDiscSuffix.FindStringSubmatch(title)
	if found == nil {
		return title, 0
	}
	disc, _ := strconv.Atoi(found[1])
	if disc == 0 {
		return title, 0
	}
	stripped := strings.TrimSpace(title[:len(title)-len(found[0])])
	if stripped == "" {
		return title, 0
	}
	return stripped, disc
}

// discTrackInName reads "Artist - 1-01 - Title" or "Artist - CD2 - Title": the disc, and the track when the name says it.
func discTrackInName(stem string) (disc, track int) {
	for _, segment := range strings.Split(stem, " - ") {
		segment = strings.TrimSpace(segment)
		if found := nameDiscTrackSegment.FindStringSubmatch(segment); found != nil {
			disc, _ = strconv.Atoi(found[1])
			track, _ = strconv.Atoi(found[2])
			return disc, track
		}
		if found := nameDiscSegment.FindStringSubmatch(segment); found != nil {
			disc, _ = strconv.Atoi(found[1])
			return disc, 0
		}
	}
	return 0, 0
}

// discOfPath is the disc a file's folder, name or album tag names, in that order of trust, and where it read it.
func discOfPath(relPath, album string) (int, string) {
	if relPath != "" {
		folder := path.Base(path.Dir(relPath))
		if disc, ok := inspect.DiscNumber(folder); ok {
			return disc, fromFolder
		}
		if disc, _ := discTrackInName(strings.TrimSuffix(path.Base(relPath), path.Ext(relPath))); disc > 0 {
			return disc, fromName
		}
	}
	if _, disc := StripDiscSuffix(album); disc > 0 {
		return disc, fromAlbum
	}
	return 0, ""
}
