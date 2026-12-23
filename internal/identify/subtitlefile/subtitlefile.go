// Package subtitlefile reads what a sidecar subtitle's file name says: its language, whether it carries only forced
// lines or is made for the hearing impaired, and its format. Every media type that holds video reads names through it.
package subtitlefile

import (
	"path"
	"strings"

	"github.com/makearr/Solarr/internal/platform/language"
)

// formats are the subtitle containers read as sidecars.
var formats = map[string]bool{"srt": true, "ass": true, "ssa": true, "sub": true, "vtt": true, "sup": true, "idx": true}

// Track is one subtitle a file name describes.
type Track struct {
	// Language is ISO 639-1; empty when the name gives none.
	Language string
	Forced   bool
	// HearingImpaired is set by the "hi", "sdh" and "cc" markers.
	HearingImpaired bool
	Format          string
}

// IsSubtitle says a file name has a subtitle extension.
func IsSubtitle(name string) bool {
	return formats[strings.ToLower(strings.TrimPrefix(path.Ext(name), "."))]
}

// Of reads a sidecar's name: the dot-separated tags after the video's own name ("Film.en.forced.srt"). ok is false for
// a name that is not a subtitle.
func Of(name string) (track Track, ok bool) {
	if !IsSubtitle(name) {
		return Track{}, false
	}
	base := path.Base(name)
	track.Format = strings.ToLower(strings.TrimPrefix(path.Ext(base), "."))
	parts := strings.Split(strings.TrimSuffix(base, path.Ext(base)), ".")
	// The first part is the title, so a bare "en.srt" is a name, not a language.
	for _, part := range parts[min(1, len(parts)):] {
		switch tag := strings.ToLower(strings.TrimSpace(part)); tag {
		case "forced":
			track.Forced = true
		case "hi", "sdh", "cc":
			track.HearingImpaired = true
		default:
			if code := language.Code(tag); code != "" && track.Language == "" {
				track.Language = code
			}
		}
	}
	return track, true
}
