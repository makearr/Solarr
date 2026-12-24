package importjob

import (
	"path"
	"strings"

	"github.com/makearr/Solarr/internal/platform/filekind"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// unitsRoot is the folder a source's unit paths are relative to: the source itself, or for a loose file (one with no
// folder of its own) the folder it lies in, with own then naming the file and the companions that carry its name.
func unitsRoot(fsys fsx.FS, sourcePath string) (root string, own []string) {
	info, err := fsys.Stat(sourcePath)
	if err != nil || info.IsDir {
		return sourcePath, nil
	}
	root, name := path.Dir(sourcePath), path.Base(sourcePath)
	own = []string{name}
	entries, err := fsys.ReadDir(root)
	if err != nil {
		return root, own
	}
	for _, entry := range entries {
		if !entry.IsDir && entry.Name != name && companionOf(name, entry.Name) {
			own = append(own, entry.Name)
		}
	}
	return root, own
}

// companionOf says a file is named after a loose one, as "Film.de.srt" is after "Film.mkv"; another copy of the media is not.
func companionOf(name, other string) bool {
	stem := strings.TrimSuffix(name, path.Ext(name))
	return strings.HasPrefix(other, stem+".") && !isMedia(other)
}

// nameOfSource is the release name a source carries in its own: the folder's, or a loose file's without its extension.
func nameOfSource(sourcePath string, loose bool) string {
	name := path.Base(sourcePath)
	if loose {
		return strings.TrimSuffix(name, path.Ext(name))
	}
	return name
}

func isMedia(name string) bool {
	switch filekind.Of(name) {
	case filekind.Audio, filekind.Video, filekind.Book:
		return true
	}
	return false
}
