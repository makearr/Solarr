package tv

import (
	"path"
	"regexp"
	"strings"
)

// seasonFolder is a season folder as the tools and people of several countries name it, whatever a library's own format.
var seasonFolder = regexp.MustCompile(`(?i)^(?:(?:season|series|staffel|saison|temporada|stagione|seizoen)[ ._-]*\d+|s\d{1,4}|specials?)$`)

// folderOf answers the series folder of an episode file's path below its root.
type folderOf func(relPath string) string

// seriesFolderOf is the folder above an episode file's season folder, or the file's own folder when it has none.
func seriesFolderOf(relPath string) string {
	directory := path.Dir(relPath)
	if seasonFolder.MatchString(path.Base(directory)) {
		return path.Dir(directory)
	}
	return directory
}

// SeriesFolders is seriesFolderOf that also knows the library's own season and specials folder formats. Those are
// believed only of a folder inside another one, since a format may read like the name of a series.
func (n Naming) SeriesFolders() func(relPath string) string {
	var formats []string
	for _, slot := range []string{SlotSeasonFolder, SlotSpecialsFolder} {
		if format := n.Formats[slot]; format != "" {
			formats = append(formats, seasonPattern(format))
		}
	}
	if len(formats) == 0 {
		return seriesFolderOf
	}
	own, err := regexp.Compile(`(?i)^(?:` + strings.Join(formats, "|") + `)$`)
	if err != nil {
		return seriesFolderOf
	}
	return func(relPath string) string {
		directory := path.Dir(relPath)
		if parent := path.Dir(directory); parent != "." && own.MatchString(path.Base(directory)) {
			return parent
		}
		return seriesFolderOf(relPath)
	}
}

var formatToken = regexp.MustCompile(`\{[^{}]*\}`)

// seasonPattern is a folder format as a pattern of the names it makes: its season a number, any other token anything.
func seasonPattern(format string) string {
	var pattern strings.Builder
	at := 0
	for _, token := range formatToken.FindAllStringIndex(format, -1) {
		pattern.WriteString(regexp.QuoteMeta(format[at:token[0]]))
		if strings.HasPrefix(strings.ToLower(format[token[0]:]), "{season") {
			pattern.WriteString(`\d+`)
		} else {
			pattern.WriteString(`.*`)
		}
		at = token[1]
	}
	pattern.WriteString(regexp.QuoteMeta(format[at:]))
	return pattern.String()
}
