package tv

import (
	"path"
	"time"

	"github.com/makearr/Solarr/internal/identify/parsetv"
)

// parsePath is parsetv.ParsePath without the episode it reads from a season directory for a file named by nothing.
func parsePath(relPath string, now time.Time) (parsetv.Info, bool) {
	info, ok := parsetv.ParsePath(relPath, now)
	if !ok || len(info.AbsoluteNumbers) == 0 || !seasonFolder.MatchString(path.Base(path.Dir(relPath))) {
		return info, ok
	}
	if _, named := parsetv.Parse(path.Base(relPath), now); !named {
		return parsetv.Info{}, false
	}
	return info, ok
}
