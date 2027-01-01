package batch

import (
	"path"
	"slices"
	"strings"
	"unicode"

	"github.com/makearr/Solarr/internal/identify/releasename"
)

// NameOf is the name a file is identified by: its path, unless no part of that names anything and the video's own title
// does. A title without a number is left alone, being as often an advert.
func (r MatchRequest) NameOf(relPath string) string {
	title := strings.TrimSpace(r.Scanned[relPath].Probe.Tags.First("title"))
	if !strings.ContainsFunc(title, unicode.IsDigit) || releasename.SaysNothing(title) {
		return relPath
	}
	ext := path.Ext(relPath)
	parts := strings.Split(strings.TrimSuffix(relPath, ext), "/")
	// A download's folder is often the only name it has; a library's root is not a name.
	if !r.InPlace {
		parts = append(parts, path.Base(r.SourcePath))
	}
	if slices.ContainsFunc(parts, func(part string) bool { return !releasename.SaysNothing(part) }) {
		return relPath
	}
	return strings.ReplaceAll(title, "/", " ") + ext
}
