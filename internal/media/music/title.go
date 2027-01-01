package music

import (
	"path"
	"regexp"
	"strings"

	"github.com/makearr/Solarr/internal/identify/parse"
	"github.com/makearr/Solarr/internal/importing/inspect"
)

// formatFolder is a subfolder named only for the encoding its files are in.
var formatFolder = regexp.MustCompile(`(?i)^(?:flac|mp3|m4a|aac|alac|ogg|opus|wav)(?:[ ._-]?(?:320|v0|v2|16[ ._-]?bit|24[ ._-]?bit))?$`)

// albumTitleFallback names a work when no album tag was readable: the containing directory, which is how a
// Lidarr-managed library already names an album folder. A disc or format folder hands on to the release's folder.
func albumTitleFallback(relPath string) string {
	dir := path.Dir(relPath)
	if dir == "." || dir == "/" {
		return strings.TrimSuffix(path.Base(relPath), path.Ext(relPath))
	}
	for outer := path.Dir(dir); outer != "." && outer != "/" && partFolder(path.Base(dir)); outer = path.Dir(outer) {
		// "Artist/Vol. 4" is an album of that name: only a folder naming both takes over.
		named := parse.Parse(path.Base(outer)).Identity
		if named.Artist != "" && named.Album != "" {
			return path.Base(outer)
		}
		if !partFolder(path.Base(outer)) {
			break
		}
		dir = outer
	}
	return path.Base(dir)
}

func partFolder(name string) bool {
	_, disc := inspect.DiscNumber(name)
	return disc || formatFolder.MatchString(name)
}
