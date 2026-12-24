package movie

import (
	"path"
	"strings"

	"github.com/makearr/Solarr/internal/identify/nfo"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// NFOIDs reads the movie ids a file's nfo names: "<file name>.nfo" beside it, else "movie.nfo". A missing or
// unreadable file names none.
func NFOIDs(fsys fsx.FS, filePath string) IDs {
	stem := strings.TrimSuffix(filePath, path.Ext(filePath))
	for _, candidate := range []string{stem + ".nfo", path.Join(path.Dir(filePath), "movie.nfo")} {
		if ids := nfo.Read(fsys, candidate, MediaType); ids.TMDB != 0 || ids.IMDb != "" {
			return IDs{TMDB: ids.TMDB, IMDb: ids.IMDb}
		}
	}
	return IDs{}
}
