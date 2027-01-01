package inspect

import (
	"path"

	"github.com/makearr/Solarr/internal/importing/rules"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// UnfinishedIn names a file at or under source that is still being written, "" for none; at most limit entries are
// looked at.
func UnfinishedIn(fsys fsx.FS, source string, limit int) string {
	if rules.Unfinished(path.Base(source)) {
		return path.Base(source)
	}
	pending := []string{source}
	for seen := 0; len(pending) > 0 && seen < limit; {
		current := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		children, err := fsys.ReadDir(current)
		if err != nil {
			continue
		}
		for _, child := range children {
			seen++
			if rules.Unfinished(child.Name) {
				return child.Name
			}
			if child.IsDir {
				pending = append(pending, path.Join(current, child.Name))
			}
		}
	}
	return ""
}
